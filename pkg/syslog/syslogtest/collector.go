// Package syslogtest is a syslog collector for the tests: it keeps the lines it is sent.
package syslogtest

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Collector is one that listens on this computer.
type Collector struct {
	// Address is it, as tls://127.0.0.1:41234, and Authority what its certificate is signed by.
	Address, Authority string

	listens io.Closer
	mu      sync.Mutex
	lines   []string
	conns   []net.Conn
	came    int
}

// New is one that is reached by udp, tcp or tls.
func New(t testing.TB, way string) *Collector {
	t.Helper()
	c := &Collector{}
	if way == "udp" {
		conn, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		c.Address, c.listens = "udp://"+conn.LocalAddr().String(), conn
		go func() {
			buf := make([]byte, 64<<10)
			for {
				n, _, err := conn.ReadFrom(buf)
				if err != nil {
					return
				}
				c.take(string(buf[:n]))
			}
		}()
		t.Cleanup(c.Close)
		return c
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if way == "tls" {
		cert, authority := certificate(t)
		c.Authority = authority
		ln = tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	}
	c.Address, c.listens = way+"://"+ln.Addr().String(), ln
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			c.mu.Lock()
			c.conns, c.came = append(c.conns, conn), c.came+1
			c.mu.Unlock()
			go c.reads(conn)
		}
	}()
	t.Cleanup(c.Close)
	return c
}

// reads takes the lines of a stream, each after how many octets it has (RFC 6587).
func (c *Collector) reads(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	for {
		count, err := r.ReadString(' ')
		if err != nil {
			return
		}
		n, err := strconv.Atoi(strings.TrimSpace(count))
		if err != nil {
			c.take("NO COUNT: " + count)
			return
		}
		line := make([]byte, n)
		if _, err := io.ReadFull(r, line); err != nil {
			return
		}
		c.take(string(line))
	}
}

func (c *Collector) take(line string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lines = append(c.lines, line)
}

// Lines are those it has.
func (c *Collector) Lines() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.lines)
}

// Connections is how many were made to it.
func (c *Collector) Connections() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.came
}

// Wait waits until it has these lines and no other.
func (c *Collector) Wait(t testing.TB, want ...string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !slices.Equal(c.Lines(), want); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("it has %q, not %q", c.Lines(), want)
		}
	}
}

// Hang ends the connections there are, and goes on listening.
func (c *Collector) Hang() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, conn := range c.conns {
		conn.Close()
	}
	c.conns = nil
}

// Close ends it.
func (c *Collector) Close() {
	c.listens.Close()
	c.Hang()
}

func certificate(t testing.TB) (tls.Certificate, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	x := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, x, x, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}
