package fido

import (
	"bytes"
	"context"
	"crypto/sha256"
	"net"
	"testing"
)

// For the tests, which ask keys made of software.

func ports(keys []net.Conn) (out []port) {
	for _, k := range keys {
		out = append(out, k)
	}
	return out
}

func MakeOn(ctx context.Context, r Request, keys ...net.Conn) (Answer, error) {
	return anyOf(ctx, ports(keys), func(c *channel, ctx context.Context) (Answer, error) { return c.make(ctx, r) })
}

func SignOn(ctx context.Context, r Request, keys ...net.Conn) (Answer, error) {
	return anyOf(ctx, ports(keys), func(c *channel, ctx context.Context) (Answer, error) { return c.sign(ctx, r) })
}

var IsWrong = func(t *testing.T, public []byte) bool {
	t.Helper()
	_, err := verifier(public)
	return err != nil
}

// Signs says whether signature is of data and clientData, by this key.
func Signs(public, data, clientData, signature []byte) bool {
	is, err := verifier(public)
	digest := sha256.Sum256(clientData)
	sum := sha256.Sum256(append(bytes.Clone(data), digest[:]...))
	return err == nil && is(sum[:], signature)
}
