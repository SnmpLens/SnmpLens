package backup

import (
	"bufio"
	"bytes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// What a server keeps may be gigabytes, and is all of it worth keeping from others: its
// backup is a stream, sealed whole under a passphrase, a piece at a time.
//
// Two lines come first, in the clear: what the file is, and what the key was worked out of
// the passphrase with. Each piece is numbered, and the last one marked, in what seals it;
// and the two lines are authenticated with each. So a piece that was changed, moved, added
// or taken away is known, and so is a file that was cut short. The key is of one file: its
// salt is drawn for it.

const (
	streamKind = "SnmpLens server backup, 1"
	pieceSize  = 64 << 10
	// maxHead bounds the two lines.
	maxHead = 4096
)

// StreamHead says what a sealed file is, to whoever has no passphrase.
type StreamHead struct {
	CreatedAt  string `json:"createdAt"`
	AppVersion string `json:"appVersion"`
	kdf
}

// Seal writes on w what only the passphrase opens. Nothing is whole until it is closed.
func Seal(w io.Writer, passphrase, appVersion string) (io.WriteCloser, error) {
	if len([]rune(passphrase)) < MinPassphrase {
		return nil, errShort
	}
	h := StreamHead{CreatedAt: time.Now().UTC().Format(time.RFC3339), AppVersion: appVersion, kdf: newKDF()}
	gcm, err := cipherFor(passphrase, h.kdf)
	if err != nil {
		return nil, err
	}
	line, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}
	head := fmt.Appendf(nil, "%s\n%s\n", streamKind, line)
	if _, err := w.Write(head); err != nil {
		return nil, err
	}
	return &sealer{to: w, pieces: pieces{gcm: gcm, head: head}, waiting: make([]byte, 0, pieceSize)}, nil
}

// pieces is what seals and opens the pieces of one file, in order.
type pieces struct {
	gcm  cipher.AEAD
	head []byte
	n    uint64
}

func (p *pieces) nonce(last bool) []byte {
	nonce := make([]byte, p.gcm.NonceSize())
	binary.BigEndian.PutUint64(nonce[3:], p.n)
	if last {
		nonce[11] = 1
	}
	p.n++
	return nonce
}

type sealer struct {
	to io.Writer
	pieces
	waiting []byte
	err     error
}

func (s *sealer) Write(b []byte) (n int, err error) {
	for len(b) > 0 && s.err == nil {
		// One that is full waits for something to follow it: the last is marked.
		if len(s.waiting) == pieceSize {
			s.put(false)
		}
		k := min(len(b), pieceSize-len(s.waiting))
		s.waiting = append(s.waiting, b[:k]...)
		b, n = b[k:], n+k
	}
	return n, s.err
}

func (s *sealer) put(last bool) {
	if s.err == nil {
		_, s.err = s.to.Write(s.gcm.Seal(nil, s.nonce(last), s.waiting, s.head))
		s.waiting = s.waiting[:0]
	}
}

func (s *sealer) Close() error {
	s.put(true)
	err := s.err
	if err == nil {
		s.err = errors.New("the backup is closed")
	}
	return err
}

// ErrDamaged is a sealed file that is not whole, or was changed since it was written.
var ErrDamaged = errors.New("this backup is damaged: it was cut short, or changed since it was written")

// Unseal reads what Seal wrote. What comes before an error is not to be used.
func Unseal(r io.Reader, passphrase string) (io.Reader, StreamHead, error) {
	var h StreamHead
	from := bufio.NewReaderSize(r, pieceSize+1024)
	var head []byte
	for range 2 {
		line, err := from.ReadSlice('\n')
		if err != nil || len(head)+len(line) > maxHead {
			return nil, h, errNotStream
		}
		if len(head) == 0 && string(line) != streamKind+"\n" {
			if bytes.HasPrefix(line, []byte("SnmpLens server backup, ")) {
				return nil, h, errors.New("this backup is of a later version of SnmpLens, and is read by one")
			}
			return nil, h, errNotStream
		}
		head = append(head, line...)
	}
	_, line, _ := bytes.Cut(head, []byte("\n"))
	if json.Unmarshal(line, &h) != nil {
		return nil, h, errNotStream
	}
	if err := h.usable(); err != nil {
		return nil, h, err
	}
	gcm, err := cipherFor(passphrase, h.kdf)
	if err != nil {
		return nil, h, err
	}
	o := &opener{from: from, pieces: pieces{gcm: gcm, head: head}, sealed: make([]byte, pieceSize+gcm.Overhead())}
	// The first one says whether the passphrase is the one, or was changed: the two are not
	// told apart.
	if o.next(); errors.Is(o.err, ErrDamaged) {
		return nil, h, errOther
	}
	return o, h, nil
}

var errOther = fmt.Errorf("%w, or it was damaged since it was written", ErrPassphrase)

var errNotStream = errors.New("this is not the backup of a SnmpLens server")

type opener struct {
	from *bufio.Reader
	pieces
	sealed, plain []byte
	last          bool
	err           error
}

func (o *opener) Read(b []byte) (int, error) {
	for len(o.plain) == 0 {
		if o.err != nil {
			return 0, o.err
		}
		if o.last {
			return 0, io.EOF
		}
		o.next()
	}
	n := copy(b, o.plain)
	o.plain = o.plain[n:]
	return n, nil
}

func (o *opener) next() {
	n, err := io.ReadFull(o.from, o.sealed)
	switch {
	case err == nil:
		// A full one may be the last.
		_, more := o.from.Peek(1)
		if more != nil && !errors.Is(more, io.EOF) {
			o.err = more
			return
		}
		o.last = more != nil
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		o.last = true
	default:
		o.err = err
		return
	}
	if o.plain, err = o.gcm.Open(o.sealed[:0], o.nonce(o.last), o.sealed[:n], o.head); err != nil {
		o.plain, o.err = nil, ErrDamaged
	}
}
