package accounts

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// A password is kept as Argon2id leaves it, written as everybody writes it, with what it
// was worked out by: "$argon2id$v=19$m=65536,t=3,p=4$SALT$HASH". Those made before a day
// it is worked out harder go on being good.

// work is what one takes to work out: RFC 9106's second parameter set, as pkg/backup's.
type work struct {
	memory, times uint32
	lanes         uint8
}

var ours = work{memory: 64 * 1024, times: 3, lanes: 4}

const (
	saltSize, hashSize = 16, 32
	mostMemory         = 1 << 20 // 1 GB, in KB
)

func (w work) of(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(normal(password)), salt, w.times, w.memory, w.lanes, hashSize)
}

// nobodys is what the password of a name nobody has is compared with, for as long.
var nobodys = written(ours, make([]byte, saltSize), make([]byte, hashSize))

func written(w work, salt, hash []byte) string {
	e := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, w.memory, w.times, w.lanes, e(salt), e(hash))
}

func newSalt() []byte {
	salt := make([]byte, saltSize)
	rand.Read(salt)
	return salt
}

// keep is a password as it is kept.
func keep(password string) string { return keepWith(password, newSalt()) }

func keepWith(password string, salt []byte) string {
	return written(ours, salt, ours.of(password, salt))
}

// is says that a password is the one kept.
func is(password, kept string) bool {
	w, salt, hash, ok := read(kept)
	return ok && subtle.ConstantTimeCompare(w.of(password, salt), hash) == 1
}

// like is a password as it would be kept beside kept, worked out as that one was: "" when that
// cannot be read.
func like(password, kept string) string {
	w, salt, _, ok := read(kept)
	if !ok {
		return ""
	}
	return written(w, salt, w.of(password, salt))
}

func read(kept string) (w work, salt, hash []byte, ok bool) {
	parts := strings.Split(kept, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return w, nil, nil, false
	}
	if n, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &w.memory, &w.times, &w.lanes); n != 3 || err != nil ||
		w.memory > mostMemory || w.times == 0 || w.times > 100 || w.lanes == 0 {
		return w, nil, nil, false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return w, nil, nil, false
	}
	hash, err = base64.RawStdEncoding.DecodeString(parts[5])
	return w, salt, hash, err == nil && len(hash) == hashSize
}
