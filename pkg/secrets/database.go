package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"SnmpLens/pkg/database"
)

// A server's secrets are in its database with the rest, each sealed by itself, AES-256-GCM
// with the reference it is kept under as the associated data: one put in the place of
// another does not open. The key is no part of the database (internal/server, key.go), so
// a copy of it, or somebody who may read it, has nothing.

type dbStore struct {
	db     *database.DB
	gcm    cipher.AEAD
	key    string // KeyName
	sealed string // Backend
}

// NewKey is a key nobody chose.
func NewKey() []byte {
	key := make([]byte, 32)
	rand.Read(key)
	return key
}

// KeyName tells one key from another, and says nothing of either.
func KeyName(key []byte) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("snmplens key name 1"))
	return hex.EncodeToString(m.Sum(nil)[:6])
}

// steps are the changes of the tables (database.Step).
var steps = []database.Step{{Name: "the secrets", SQL: `CREATE TABLE secrets (
	ref        TEXT PRIMARY KEY,
	sealed     <bytes> NOT NULL, -- the nonce, then what it seals
	key_name   TEXT NOT NULL,    -- which key, by the name it is told by
	changed_at <time> NOT NULL
)`}}

// ErrOtherKey is a database whose secrets were sealed with another key.
var ErrOtherKey = errors.New("the identifiers it keeps were sealed with another key")

// OpenIn is the store kept in a database, sealed with key, and backend says where that is.
func OpenIn(db *database.DB, key []byte, backend string) (Store, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if err := db.Migrate("secrets", steps); err != nil {
		return nil, err
	}
	s := &dbStore{db: db, gcm: gcm, key: KeyName(key), sealed: backend}
	var other string
	switch err := db.QueryRow(`SELECT key_name FROM secrets WHERE key_name <> ? LIMIT 1`, s.key).Scan(&other); {
	case errors.Is(err, sql.ErrNoRows):
		return s, nil
	case err != nil:
		return nil, err
	}
	return nil, fmt.Errorf("%w: it is the one named %s, and this one is %s", ErrOtherKey, other, s.key)
}

// Sealed says how many secrets a database keeps: with some, a key that is not there is one
// that was lost, and not one to make.
func Sealed(db *database.DB) (n int, err error) {
	if err := db.Migrate("secrets", steps); err != nil {
		return 0, err
	}
	return n, db.QueryRow(`SELECT COUNT(*) FROM secrets`).Scan(&n)
}

func (s *dbStore) Backend() string { return s.sealed }

func (s *dbStore) Get(ref string) (string, error) {
	got, err := s.getMany([]string{ref})
	if err != nil {
		return "", err
	}
	v, ok := got[ref]
	if !ok {
		return "", ErrNotFound
	}
	return v, nil
}

func (s *dbStore) Set(ref, secret string) error { return s.setMany(map[string]string{ref: secret}) }

func (s *dbStore) Delete(ref string) error { return s.Set(ref, "") }

func (s *dbStore) setMany(secrets map[string]string) error {
	for _, secret := range secrets {
		if len(secret) > MaxSecretLen {
			return ErrTooLong
		}
	}
	now := database.Stamp(time.Now())
	return s.db.In(func(tx *database.Tx) error {
		// In one order, or two that write the same ones would each wait for the other.
		for _, ref := range slices.Sorted(maps.Keys(secrets)) {
			if secrets[ref] == "" {
				if _, err := tx.Exec(`DELETE FROM secrets WHERE ref = ?`, ref); err != nil {
					return err
				}
				continue
			}
			if _, err := tx.Exec(`INSERT INTO secrets (ref, sealed, key_name, changed_at) VALUES (?, ?, ?, ?)
				ON CONFLICT (ref) DO UPDATE SET sealed = excluded.sealed, key_name = excluded.key_name, changed_at = excluded.changed_at`,
				ref, s.seal(ref, secrets[ref]), s.key, now); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *dbStore) seal(ref, secret string) []byte {
	nonce := make([]byte, s.gcm.NonceSize())
	rand.Read(nonce)
	return s.gcm.Seal(nonce, nonce, []byte(secret), []byte(ref))
}

func (s *dbStore) open(ref string, sealed []byte) (string, error) {
	if n := s.gcm.NonceSize(); len(sealed) >= n {
		if plain, err := s.gcm.Open(nil, sealed[:n], sealed[n:], []byte(ref)); err == nil {
			return string(plain), nil
		}
	}
	return "", fmt.Errorf("secrets: what is kept as %s cannot be opened: it was changed since it was sealed", ref)
}

// atOnce is how many are asked for in one question.
const atOnce = 200

func (s *dbStore) getMany(refs []string) (map[string]string, error) {
	out := make(map[string]string, len(refs))
	for some := range slices.Chunk(refs, atOnce) {
		args := make([]any, len(some))
		for i, ref := range some {
			args[i] = ref
		}
		rows, err := s.db.Query(`SELECT ref, sealed FROM secrets WHERE ref IN (?`+strings.Repeat(", ?", len(some)-1)+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var ref string
			var sealed []byte
			if err = rows.Scan(&ref, &sealed); err == nil {
				out[ref], err = s.open(ref, sealed)
			}
			if err != nil {
				rows.Close()
				return nil, err
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}
