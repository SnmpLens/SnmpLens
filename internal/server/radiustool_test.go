package server

import (
	"crypto/hmac"
	"crypto/md5"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/radius"
)

// letsIn is a RADIUS server that lets in whoever knows its secret.
func letsIn(t *testing.T, secret string) (at string) {
	t.Helper()
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	go func() {
		buf := make([]byte, 4096)
		for {
			n, from, err := c.ReadFrom(buf)
			if err != nil {
				return
			}
			b := append([]byte{2, buf[1], 0, 38}, buf[4:20]...) // Access-Accept
			b = append(append(b, 80, 18), make([]byte, 16)...)
			h := hmac.New(md5.New, []byte(secret))
			h.Write(b)
			copy(b[22:], h.Sum(nil))
			sum := md5.Sum(append(append([]byte(nil), b...), secret...))
			copy(b[4:], sum[:])
			if n > 20 {
				_, _ = c.WriteTo(b, from)
			}
		}
	}()
	return c.LocalAddr().String()
}

// An account is tried from the server, and neither its password nor the secret is written
// anywhere: not in what is recorded, nor in what comes back, nor in a file.
func TestAnAccountIsTriedFromTheServer(t *testing.T) {
	t.Parallel()
	r := withTools(t, map[string]accounts.Rights{"alice": {Role: operator}, "bob": {Role: reader}, "dora": {Role: operator, Groups: []string{"g-here"}}})
	at := letsIn(t, "shared by the two")
	ask := []any{radius.Request{Server: at, Method: radius.PAP, Secret: "shared by the two", User: "carol", Password: "never to be written", Timeout: 5 * time.Second}}
	for _, who := range []string{"bob", "dora"} {
		if err := r.come(who).ask("TeamTryRADIUS", ask); !errors.Is(err, team.NotYours) {
			t.Errorf("%s tries an account: %v", who, err)
		}
	}
	parts, report := 0, radius.Report{}
	if err := r.come("alice").Call(t.Context(), func(b json.RawMessage) {
		parts++
		if strings.Contains(string(b), "never to be") || strings.Contains(string(b), "shared by") {
			t.Errorf("%s", b)
		}
	}, "TeamTryRADIUS", ask, &report); err != nil {
		t.Fatal(err)
	}
	if !report.Done || report.Outcome != radius.Accepted || parts == 0 {
		t.Errorf("%d parts, then %+v", parts, report)
	}
	if got := written(t, r.record, func(d Done) bool { return d.What == "tool.radius" && d.Code == "" }); len(got) != 1 || got[0].About != at+", pap, carol" {
		t.Errorf("it is written as %+v", got)
	}
	_ = filepath.WalkDir(r.place.Dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if b, err := os.ReadFile(path); err == nil && (strings.Contains(string(b), "never to be written") || strings.Contains(string(b), "shared by the two")) {
			t.Errorf("%s has it", path)
		}
		return nil
	})
}
