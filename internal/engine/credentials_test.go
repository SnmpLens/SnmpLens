package engine

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"SnmpLens/pkg/database"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/secrets"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
)

// moody is a secret store that answers why instead, while there is one.
type moody struct {
	secrets.Store
	why atomic.Pointer[error]
}

func (m *moody) fails(why error) { m.why.Store(&why) }

func (m *moody) now() error {
	if why := m.why.Load(); why != nil {
		return *why
	}
	return nil
}

func (m *moody) Get(ref string) (string, error) {
	if err := m.now(); err != nil {
		return "", err
	}
	return m.Store.Get(ref)
}

func (m *moody) Set(ref, secret string) error {
	if err := m.now(); err != nil {
		return err
	}
	return m.Store.Set(ref, secret)
}

func newMoodyApp(t *testing.T) (*Engine, *moody) {
	eng := newTestApp(t)
	m := &moody{Store: eng.secrets}
	eng.secrets = m
	return eng, m
}

// An alert sent without its token is refused for good by whoever it was for, and one more
// is lost: it waits until the token can be read.
func TestAnAlertDoesNotLeaveWithoutItsCredential(t *testing.T) {
	eng, store := newMoodyApp(t)
	var asked, refused atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if r.Header.Get("Authorization") != "Bearer THE-TOKEN" {
			refused.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		asked.Add(1)
	}))
	defer srv.Close()
	sink, err := eng.NotifySaveSink(notify.SinkConfig{Name: "NOC", Kind: notify.SinkWebhook, Enabled: true,
		Webhook: notify.WebhookConfig{URL: srv.URL}, Secret: "THE-TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	eng.initDispatcher()
	defer eng.dispatcher.Stop()
	store.fails(errors.New("the keychain is locked"))
	if err := eng.storage.EnqueueDeliveries(trapEvent(1), []string{sink.ID}, "s", "b"); err != nil {
		t.Fatal(err)
	}
	eng.dispatcher.Drain()
	list, err := eng.NotifyListDeliveries("", 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("%+v, %v", list, err)
	}
	if d := list[0]; d.State != "pending" || d.Attempts != 1 || !strings.Contains(d.LastError, "the keychain is locked") {
		t.Errorf("while its token cannot be read: %+v", d)
	}
	if sinks, err := eng.NotifyListSinks(); err != nil || !sinks[0].HasSecret {
		t.Errorf("the destination says it has no credential: %+v, %v", sinks, err)
	}
	store.fails(nil)
	if err := eng.NotifyRetryDelivery(list[0].ID); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(30 * time.Second); asked.Load() == 0 && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
	}
	if asked.Load() != 1 || refused.Load() != 0 {
		t.Errorf("%d arrived and %d without a token", asked.Load(), refused.Load())
	}
}

// Asked with nothing, a device says nothing, which is what one that is down does.
func TestASessionDoesNotAskWithoutItsCredentials(t *testing.T) {
	eng, store := newMoodyApp(t)
	eng.snmpClient = snmp.NewClient()
	dev := simtest.Start(t, simulator.Device{Community: "its-own"})
	const oid = "1.3.6.1.2.1.1.3.0"
	draft := SessionDraft{Name: "s", OIDs: []string{oid}, Targets: []string{dev.Target()}, IntervalMs: 1000, SnmpVersion: "v2c",
		Conn: MonitorConnection{Community: "its-own", TimeoutSec: 1}}

	store.fails(errors.New("the keychain is locked"))
	if id, err := eng.MonitorCreate(draft); err == nil || id != "" {
		t.Errorf("one whose credentials were not kept was made: %q, %v", id, err)
	}
	if list, err := eng.MonitorLoadSessions(); err != nil || len(list) != 0 {
		t.Errorf("and is there: %+v, %v", list, err)
	}
	store.fails(nil)
	id, err := eng.MonitorCreate(draft)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := eng.findSession(id)
	if err != nil {
		t.Fatal(err)
	}

	store.fails(database.ErrAway)
	fetch := eng.buildFetch(sess)
	if got := fetch(context.Background(), []string{oid}, sess.Targets); len(got) != 0 {
		t.Errorf("a database that is away is no device that is down: %+v", got)
	}
	store.fails(errors.New("the keychain is locked"))
	if got := fetch(context.Background(), []string{oid}, sess.Targets); len(got) != 1 || !strings.Contains(got[0].Error, "the keychain is locked") {
		t.Errorf("%+v", got)
	}
	store.fails(nil)
	if got := fetch(context.Background(), []string{oid}, sess.Targets); len(got) != 1 || got[0].Error != "" || got[0].Value == nil {
		t.Errorf("once they can be read: %+v", got)
	}
}
