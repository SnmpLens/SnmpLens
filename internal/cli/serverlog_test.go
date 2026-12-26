package cli

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/syslog"
)

// logOf is the log of a server that is asked for this one.
func logOf(level, format, collector string) (*logs.Log, *syslog.Collector, *strings.Builder, error) {
	var said strings.Builder
	c := serverCommand{errs: &said, level: level, format: format, syslog: collector}
	log, to, err := c.logs()
	return log, to, &said, err
}

func TestTheLogOfAServerIsAsItIsAsked(t *testing.T) {
	log, to, said, err := logOf("", "", "")
	if err != nil || to != nil || log.Level() != slog.LevelInfo {
		t.Fatalf("with nothing asked: %v, %v", to, err)
	}
	slog.New(log).Info("done", "who", "alice")
	if !strings.HasSuffix(said.String(), " INFO  done who=alice\n") {
		t.Errorf("%q", said)
	}

	log, _, said, err = logOf("warn", "JSON", "")
	if err != nil {
		t.Fatal(err)
	}
	slog.New(log).Info("not said")
	slog.New(log).Warn("said", "who", "alice")
	var line map[string]any
	if err := json.Unmarshal([]byte(said.String()), &line); err != nil || line["msg"] != "said" || line["who"] != "alice" || line["level"] != "WARN" {
		t.Errorf("%q: %v", said, err)
	}
	for _, asked := range [][3]string{{"loud", "", ""}, {"", "xml", ""}, {"", "", "logs.example.com"}, {"", "", "tls://logs.example.com/x"}} {
		if _, _, _, err := logOf(asked[0], asked[1], asked[2]); err == nil {
			t.Errorf("%q is taken", asked)
		}
	}
}

func TestTheCollectorOfAServer(t *testing.T) {
	if _, to, _, err := logOf("", "", "tls://logs.example.com"); err != nil || to == nil || to.String() != "tls://logs.example.com:6514" {
		t.Errorf("%v, %v", to, err)
	}
	file := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(file, []byte("no certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(envSyslogCA, file)
	if _, _, _, err := logOf("", "", "tls://logs.example.com"); err == nil {
		t.Error("an authority that is none is found once the server runs")
	}
	if _, _, _, err := logOf("", "", "tcp://logs.example.com"); err == nil || !strings.Contains(err.Error(), envSyslogCA) {
		t.Errorf("a certificate for a way that shows none: %v", err)
	}
}

// What keeps a server from starting is in its log, and said once.
func TestAServerThatDoesNotStartSaysWhyInItsLog(t *testing.T) {
	was := slog.Default()
	t.Cleanup(func() { slog.SetDefault(was) })
	t.Setenv(envLogFormat, "text")
	code, out, errs := command("", false, "--data-dir", t.TempDir())
	if code != 1 || out != "" || strings.Count(errs, " ERROR ") != 1 || strings.Contains(errs, "SnmpLens: ") {
		t.Errorf("%d, %q, %q", code, out, errs)
	}
	last := strings.TrimSpace(errs[strings.LastIndex(strings.TrimSpace(errs), "\n")+1:])
	if !strings.Contains(last, " ERROR server: ") {
		t.Errorf("it ends with %q", last)
	}
}
