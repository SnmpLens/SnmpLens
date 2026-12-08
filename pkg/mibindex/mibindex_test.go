package mibindex

import (
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

const commitA = "0123456789abcdef0123456789abcdef01234567"

func sample() *Index {
	return &Index{
		Built:  time.Date(2026, 12, 8, 6, 0, 0, 0, time.UTC),
		Engine: "github.com/gosnmp/gomib v0.13.3-0.20261119144159-7184e8af4c20",
		Sources: []BuiltSource{
			{ID: "cisco", Repo: "cisco/cisco-mibs", Commit: commitA},
			{ID: "pysnmp", Repo: "lextudio/mibs.pysnmp.com", Commit: strings.Repeat("b", 40)},
		},
		Modules: []Module{
			{Source: "cisco", Name: "CISCO-PROCESS-MIB", Path: "v2/CISCO-PROCESS-MIB.my", SHA256: strings.Repeat("a", 64),
				Size: 107423, Imports: []string{"CISCO-SMI", "SNMPv2-SMI"}, Subtrees: []string{"1.3.6.1.4.1.9.9.109"}},
			{Source: "cisco", Name: "CISCO-SMI", Path: "v2/CISCO-SMI.my", SHA256: strings.Repeat("c", 64),
				Size: 5000, Imports: []string{"SNMPv2-SMI"}, Subtrees: []string{"1.3.6.1.4.1.9"}},
			{Source: "pysnmp", Name: "CISCO-PROCESS-MIB", Path: "asn1/CISCO-PROCESS-MIB", SHA256: strings.Repeat("d", 64),
				Size: 106300, Errors: 2, Subtrees: []string{"1.3.6.1.4.1.9.9.109", "1.3.6.1.4.1.9.9.1000"}},
		},
	}
}

func encode(t *testing.T, ix *Index) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := ix.Encode(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// gz compresses text as an index arrives, to hand Decode what Encode refuses
// to write.
func gz(text string) []byte {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write([]byte(text))
	zw.Close()
	return buf.Bytes()
}

func TestAnIndexReadsBackAsWritten(t *testing.T) {
	in := sample()
	out, err := Decode(bytes.NewReader(encode(t, in)))
	if err != nil {
		t.Fatal(err)
	}
	if !out.Built.Equal(in.Built) || out.Engine != in.Engine || len(out.Sources) != 2 || len(out.Modules) != 3 {
		t.Fatalf("read back as %+v", out)
	}
	for i := range in.Modules {
		a, b := in.Modules[i], out.Modules[i]
		if a.Name != b.Name || a.Path != b.Path || a.SHA256 != b.SHA256 || a.Size != b.Size || a.Errors != b.Errors ||
			strings.Join(a.Imports, ",") != strings.Join(b.Imports, ",") || strings.Join(a.Subtrees, ",") != strings.Join(b.Subtrees, ",") {
			t.Errorf("module %d: %+v, wrote %+v", i, b, a)
		}
	}
}

// What Encode will not write, and what Decode will not read: a published index
// is the only thing either refuses, so the two must agree.
func TestEncodeRefusesWhatDecodeWould(t *testing.T) {
	for name, spoil := range map[string]func(*Index){
		"a tab in a path":          func(ix *Index) { ix.Modules[0].Path = "v2/a\tb" },
		"a path out of the source": func(ix *Index) { ix.Modules[0].Path = "../secrets" },
		"an absolute path":         func(ix *Index) { ix.Modules[0].Path = "/etc/passwd" },
		"a backslash":              func(ix *Index) { ix.Modules[0].Path = `v2\X` },
		"a checksum in capitals":   func(ix *Index) { ix.Modules[0].SHA256 = strings.Repeat("A", 64) },
		"a short commit":           func(ix *Index) { ix.Sources[0].Commit = "abc" },
		"an unknown source":        func(ix *Index) { ix.Modules[0].Source = "other" },
		"modules out of order":     func(ix *Index) { ix.Modules[0], ix.Modules[1] = ix.Modules[1], ix.Modules[0] },
		"a module given twice":     func(ix *Index) { ix.Modules[1] = ix.Modules[0] },
		"imports out of order":     func(ix *Index) { ix.Modules[0].Imports = []string{"SNMPv2-SMI", "CISCO-SMI"} },
		"subtrees out of order":    func(ix *Index) { ix.Modules[2].Subtrees = []string{"1.3.6.1.4.1.9.9.1000", "1.3.6.1.4.1.9.9.109"} },
		"a subtree with a zero":    func(ix *Index) { ix.Modules[0].Subtrees = []string{"1.3.6.01"} },
		"a name with a space":      func(ix *Index) { ix.Modules[0].Name = "CISCO PROCESS" },
		"no time":                  func(ix *Index) { ix.Built = time.Time{} },
	} {
		ix := sample()
		spoil(ix)
		if err := ix.Encode(&bytes.Buffer{}); err == nil {
			t.Errorf("%s: encoded", name)
		}
	}
}

func TestDecodeRefusesWhatIsNotAnIndex(t *testing.T) {
	good := "snmplens-mib-index 1\nbuilt 2026-12-08T06:00:00Z\nengine e\nsource cisco cisco/cisco-mibs " + commitA + "\n\n"
	line := "cisco\tX-MIB\tv2/X-MIB\t" + strings.Repeat("a", 64) + "\t10\t0\t\t1.3.6.1.4.1.9.9.1\n"
	if _, err := Decode(bytes.NewReader(gz(good + line))); err != nil {
		t.Fatalf("the reference text is refused: %v", err)
	}
	for name, text := range map[string]string{
		"another version":     strings.Replace(good, "index 1", "index 2", 1) + line,
		"an unknown header":   strings.Replace(good, "engine e", "engine e\nsigned yes", 1) + line,
		"no end of header":    strings.TrimSuffix(good, "\n"),
		"a field missing":     good + strings.Replace(line, "\t0\t", "\t", 1),
		"a size spelt twice":  good + strings.Replace(line, "\t10\t", "\t010\t", 1),
		"an arc spelt twice":  good + strings.Replace(line, "9.9.1\n", "9.9.01\n", 1),
		"a negative size":     good + strings.Replace(line, "\t10\t", "\t-10\t", 1),
		"a second built line": strings.Replace(good, "engine e", "built 2026-12-09T06:00:00Z\nengine e", 1) + line,
	} {
		if _, err := Decode(bytes.NewReader(gz(text))); err == nil {
			t.Errorf("%s: decoded", name)
		}
	}
	if _, err := Decode(strings.NewReader(good)); err == nil {
		t.Error("an index that is not gzip decoded")
	}
}

// gzip turns kilobytes into gigabytes for whoever decompresses without
// counting. The bound is reached the way Decode reaches MaxDecoded, at a size
// a test can afford.
func TestDecodeStopsAtItsBound(t *testing.T) {
	const bound = 1 << 20
	header := "snmplens-mib-index 1\nbuilt 2026-12-08T06:00:00Z\nengine e\nsource cisco cisco/cisco-mibs " + commitA + "\n\n"
	row := "cisco\tX-MIB\tv2/X-MIB\t" + strings.Repeat("a", 64) + "\t10\t0\t\t1.3\n"
	rows := strings.Repeat(row, bound/len(row)+1)
	if _, err := decode(bytes.NewReader(gz(header+rows)), bound, readOptions{}); err == nil || !strings.Contains(err.Error(), "once decompressed") {
		t.Fatalf("decoded past its bound: %v", err)
	}
	// Under the bound, the very same rows are only a module given twice.
	if _, err := decode(bytes.NewReader(gz(header+row+row)), bound, readOptions{}); err == nil || strings.Contains(err.Error(), "once decompressed") {
		t.Fatalf("a small index hit the bound: %v", err)
	}
}

func TestASignatureNamesItsKey(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	data := encode(t, sample())
	sig, err := Sign(data, hex.EncodeToString(priv))
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(data, sig, hex.EncodeToString(pub)); err != nil {
		t.Errorf("its own key: %v", err)
	}
	if err := Verify(data, sig, hex.EncodeToString(other)); err == nil {
		t.Error("another key accepted the signature")
	}
	if err := Verify(append(data, 0), sig, hex.EncodeToString(pub)); err == nil {
		t.Error("a changed index kept its signature")
	}
	if got, _ := PublicOf(hex.EncodeToString(priv)); got != hex.EncodeToString(pub) {
		t.Errorf("PublicOf = %s", got)
	}
	if err := Verify(data, sig); err == nil {
		t.Error("an index signed with a key this build does not embed was accepted")
	}
}

func TestEveryEmbeddedPublicKeyIsAKey(t *testing.T) {
	for _, k := range PublicKeys {
		if raw, err := hex.DecodeString(k); err != nil || len(raw) != ed25519.PublicKeySize {
			t.Errorf("%q is not an Ed25519 public key in hex", k)
		}
	}
}

func TestTheDiffSaysWhatMoved(t *testing.T) {
	old := sample()
	next := sample()
	next.Sources[0].Commit = strings.Repeat("e", 40)
	next.Modules[0].SHA256 = strings.Repeat("f", 64) // CISCO-PROCESS-MIB changed
	next.Modules[1].Path = "v2/moved/CISCO-SMI.my"   // CISCO-SMI moved
	next.Modules = append(next.Modules[:2], Module{Source: "cisco", Name: "CISCO-TC", Path: "v2/CISCO-TC.my",
		SHA256: strings.Repeat("1", 64), Size: 1}, next.Modules[2])
	next.Modules = next.Modules[:3] // pysnmp's module removed
	c := Diff(old, next)
	if c.Empty() {
		t.Fatal("nothing changed, says the diff")
	}
	cisco, pysnmp := c.Sources[0], c.Sources[1]
	if strings.Join(cisco.Changed, ",") != "CISCO-PROCESS-MIB" || strings.Join(cisco.Moved, ",") != "CISCO-SMI" ||
		strings.Join(cisco.Added, ",") != "CISCO-TC" || cisco.Modules != 3 {
		t.Errorf("cisco: %+v", cisco)
	}
	if strings.Join(pysnmp.Removed, ",") != "CISCO-PROCESS-MIB" || pysnmp.Modules != 0 {
		t.Errorf("pysnmp: %+v", pysnmp)
	}
	md := c.Markdown(1)
	for _, want := range []string{"| cisco | 0123456789ab → eeeeeeeeeeee | 3 | 1 | 1 | 1 | 0 |", "**pysnmp, removed** (1): CISCO-PROCESS-MIB"} {
		if !strings.Contains(md, want) {
			t.Errorf("the report lacks %q:\n%s", want, md)
		}
	}
	if !Diff(old, sample()).Empty() {
		t.Error("the same index is a change")
	}
	if Diff(nil, sample()).Empty() {
		t.Error("a first index is no change")
	}
}

func TestTheDeclaredSourcesRead(t *testing.T) {
	src := Sources()
	if len(src) != 4 {
		t.Fatalf("%d sources", len(src))
	}
	for _, s := range src {
		if s.Licence == "" || s.Name == "" {
			t.Errorf("%s: %+v", s.ID, s)
		}
	}
	for name, doc := range map[string]string{
		"an unknown field": `{"sources":[{"id":"a","name":"A","repo":"o/r","branch":"main","paths":["."],"url":"https://x","licence":"l","pinned":"x"}]}`,
		"a path upwards":   `{"sources":[{"id":"a","name":"A","repo":"o/r","branch":"main","paths":["../x"],"url":"https://x","licence":"l"}]}`,
		"a branch option":  `{"sources":[{"id":"a","name":"A","repo":"o/r","branch":"--upload-pack=x","paths":["."],"url":"https://x","licence":"l"}]}`,
		"no licence":       `{"sources":[{"id":"a","name":"A","repo":"o/r","branch":"main","paths":["."],"url":"https://x"}]}`,
	} {
		if _, err := ParseSources([]byte(doc)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
