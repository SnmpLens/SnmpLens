package backup

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
)

const phrase = "a passphrase for a test"

func sealedOf(t *testing.T, content []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	w, err := Seal(&out, phrase, "v2.0.0")
	if err != nil {
		t.Fatal(err)
	}
	// In parts of any length, as whoever writes it does.
	for part := range slices.Chunk(content, 50_001) {
		if _, err := w.Write(part); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func unsealed(sealed []byte) ([]byte, error) {
	r, h, err := Unseal(iotest.HalfReader(bytes.NewReader(sealed)), phrase)
	if err != nil {
		return nil, err
	}
	if h.AppVersion != "v2.0.0" || h.CreatedAt == "" {
		return nil, fmt.Errorf("the head is %+v", h)
	}
	return io.ReadAll(r)
}

func TestASealedStreamIsReadWithItsPassphrase(t *testing.T) {
	for _, n := range []int{0, 1, pieceSize - 1, pieceSize, pieceSize + 1, 3 * pieceSize} {
		content := bytes.Repeat([]byte("snmp"), n/4+1)[:n]
		sealed := sealedOf(t, content)
		if n > 100 && bytes.Contains(sealed, content[:64]) {
			t.Error("it is in the clear")
		}
		if got, err := unsealed(sealed); err != nil || !bytes.Equal(got, content) {
			t.Errorf("%d octets came back as %d, %v", n, len(got), err)
		}
	}
	if _, err := Seal(io.Discard, "short", ""); err == nil {
		t.Error("a passphrase of five letters is taken")
	}
	if _, _, err := Unseal(bytes.NewReader(sealedOf(t, []byte("x"))), "another passphrase"); !errors.Is(err, ErrPassphrase) {
		t.Errorf("another passphrase: %v", err)
	}
}

func TestADamagedStreamIsNotTakenForAWholeOne(t *testing.T) {
	const piece = pieceSize + 16
	content := bytes.Repeat([]byte("0123456789abcdef"), 3*pieceSize/16)
	sealed := sealedOf(t, content)
	head := bytes.Index(sealed, []byte("}\n")) + 2
	if len(sealed) != head+3*piece {
		t.Fatalf("%d octets, %d before the pieces", len(sealed), head)
	}
	at := func(i int) []byte { return sealed[head+i*piece : head+(i+1)*piece] }
	changed := slices.Clone(sealed)
	changed[head+piece+5] ^= 1
	for what, is := range map[string][]byte{
		"cut between two pieces": sealed[:head+2*piece],
		"cut in a piece":         sealed[:len(sealed)-10],
		"two pieces exchanged":   slices.Concat(sealed[:head], at(1), at(0), at(2)),
		"a piece twice":          slices.Concat(sealed[:head], at(0), at(0), at(1), at(2)),
		"a piece less":           slices.Concat(sealed[:head], at(0), at(2)),
		"something after":        append(slices.Clone(sealed), 'x'),
		"one octet changed":      changed,
		"another date":           bytes.Replace(sealed, []byte(`"createdAt":"2`), []byte(`"createdAt":"3`), 1),
		"nothing after the head": sealed[:head],
	} {
		if _, err := unsealed(is); !errors.Is(err, ErrDamaged) && !errors.Is(err, ErrPassphrase) {
			t.Errorf("%s: %v", what, err)
		}
	}
	for what, is := range map[string]string{
		"nothing":            "",
		"another file":       "PK\x03\x04 something else\n",
		"a later one":        strings.Replace(string(sealed), "backup, 1", "backup, 2", 1),
		"one with no end":    streamKind + "\n" + strings.Repeat(" ", 1<<20),
		"one asking for all": streamKind + "\n" + `{"kdf":"argon2id","time":1,"memory":4294967295,"threads":1,"salt":"AAAAAAAAAAAAAAAAAAAAAA=="}` + "\n",
	} {
		if _, err := unsealed([]byte(is)); err == nil || errors.Is(err, ErrPassphrase) || errors.Is(err, ErrDamaged) {
			t.Errorf("%s: %v", what, err)
		}
	}
}
