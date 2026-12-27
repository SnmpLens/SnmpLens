package engine

import (
	"errors"
	"net"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/service"
)

// A trap port taken when the supervision starts — by a window's own supervision
// about to hand over to the service — is taken again once it is free: the
// service does not stay deaf to traps for the rest of its run.
func TestATakenTrapPortIsTakenOnceFree(t *testing.T) {
	holder, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	port := holder.LocalAddr().(*net.UDPAddr).Port
	holder.Close()
	// Taken on every address the listener binds, as another process would.
	busy, err := net.ListenPacket("udp", net.JoinHostPort("", itoa(port)))
	if err != nil {
		t.Skip(err)
	}

	defer func(d time.Duration) { trapRetry = d }(trapRetry)
	trapRetry = 50 * time.Millisecond

	eng := New(Options{DataDir: t.TempDir(), Config: service.Config{AutoStartTrapListener: true, TrapPort: port}})
	if err := eng.Open(); err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	eng.Start()
	if eng.TrapListenerRunning() {
		busy.Close()
		t.Skip("the system let two sockets share the port")
	}
	// And the journal says why, as the system said it.
	page, err := eng.Storage().QueryEvents(events.Filter{Categories: []string{events.CategorySystem}})
	if err != nil {
		t.Fatal(err)
	}
	said := false
	for _, e := range page.Items {
		said = said || strings.Contains(e.Summary, "port "+itoa(port)+" is taken: another program listens on it")
	}
	if !said {
		t.Errorf("no journal entry says the port is taken: %+v", page.Items)
	}
	busy.Close()
	deadline := time.Now().Add(30 * time.Second)
	for !eng.TrapListenerRunning() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !eng.TrapListenerRunning() {
		t.Fatal("the listener never took the port once it was free")
	}
}

func itoa(n int) string {
	b := []byte{}
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

// A bind refused for another reason than a taken port is journalled with THAT
// reason. On Linux, port 162 without CAP_NET_BIND_SERVICE was journalled as
// "port 162 is taken", sending the operator looking for a program that was not
// there.
func TestAStartupBindFailureIsJournalledWithItsCause(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the privileged-port rule is Linux's")
	}
	probe, err := net.ListenPacket("udp", ":162")
	if err == nil {
		probe.Close()
		t.Skip("this process may bind 162")
	}
	if !errors.Is(err, syscall.EACCES) && !errors.Is(err, syscall.EPERM) {
		t.Skipf("162 is refused for another reason here: %v", err)
	}

	eng := New(Options{DataDir: t.TempDir(), Config: service.Config{AutoStartTrapListener: true, TrapPort: 162}})
	if err := eng.Open(); err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	eng.Start()

	page, err := eng.Storage().QueryEvents(events.Filter{Categories: []string{events.CategorySystem}})
	if err != nil {
		t.Fatal(err)
	}
	var summaries []string
	for _, e := range page.Items {
		summaries = append(summaries, e.Summary)
	}
	all := strings.Join(summaries, "\n")
	if strings.Contains(all, "taken") || !strings.Contains(all, "below 1024") {
		t.Errorf("the journal says:\n%s", all)
	}
}
