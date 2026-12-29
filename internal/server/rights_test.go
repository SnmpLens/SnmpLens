package server

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"testing"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/dnscheck"
)

// What the application answers is only as safe as what is said of each method: one that
// is added is refused until somebody says who may call it, and what becomes of a call
// by somebody who does not see every target.
func TestEveryMethodSaysWhoMayCallIt(t *testing.T) {
	there := map[string]bool{}
	of := reflect.TypeOf(&guest{})
	for i := range of.NumMethod() {
		name := of.Method(i).Name
		there[name] = true
		_, says := rights[name]
		if _, not := refused[name]; says == not {
			t.Errorf("%s is to be in rights, or in refused with the reason, and not in both", name)
		}
	}
	for _, table := range []map[string]bool{keys(rights), keys(refused)} {
		for name := range table {
			if !there[name] {
				t.Errorf("%s is no method any more", name)
			}
		}
	}
}

func keys[V any](m map[string]V) map[string]bool {
	out := map[string]bool{}
	for k := range m {
		out[k] = true
	}
	return out
}

// answered are the methods internal/app answers itself, and not the supervision.
func answered(t *testing.T) map[string]bool {
	t.Helper()
	files, err := filepath.Glob("../app/*.go")
	if err != nil || len(files) == 0 {
		t.Fatal("where is internal/app?", err)
	}
	out := map[string]bool{}
	for _, f := range files {
		x, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range x.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv != nil {
				if p, ok := fn.Recv.List[0].Type.(*ast.StarExpr); ok {
					if of, ok := p.X.(*ast.Ident); ok && of.Name == "Answerer" {
						out[fn.Name.Name] = true
					}
				}
			}
		}
	}
	return out
}

// Somebody held to some groups of targets is answered of those alone: a method of the
// supervision's own answers of every device there is.
func TestWhoeverIsHeldToSomeTargetsIsAnsweredOfThose(t *testing.T) {
	own := answered(t)
	for name, r := range rights {
		if r.least != admin && r.plain == own[name] {
			t.Errorf("%s: internal/app's Answerer has to answer it, or it is plain", name)
		}
	}
	if (team.Person{Role: admin, Groups: []string{"g"}}).Scoped() {
		t.Error("an administrator is held to some groups, and calls what answers of all of them")
	}
}

// Whatever takes more than looking is written down, and says of what.
func TestWhatIsDoneIsWrittenDown(t *testing.T) {
	looks := keys(map[string]int{
		"NotifyListSinks": 0, "NotifyPreviewTemplate": 0, "NotifyTemplateVariables": 0, "NotifyDefaultBody": 0,
		"NotifyListRoutes": 0, "NotifyListDeliveries": 0, "NotifyProgramRules": 0, "NotifyTryRules": 0, "TeamKeyStatus": 0,
		"Accounts": 0, "AccountsHere": 0, "Record": 0, "Log": 0, "Directory": 0, "Provider": 0, "ProviderSaysOf": 0,
		"TeamRepeats": 0, "TeamAlerting": 0, "People": 0,
	})
	for name, r := range rights {
		if r.least == reader {
			continue
		}
		if (r.did == "") != looks[name] {
			t.Errorf("%s: what is written down of it is %q", name, r.did)
		}
	}
}

func TestWhoMay(t *testing.T) {
	read, operate, administer := team.Person{Role: reader}, team.Person{Role: operator}, team.Person{Role: admin}
	for name, want := range map[string][3]bool{
		"EventsQuery": {true, true, true}, "EventsTake": {false, true, true}, "EventsDelete": {false, false, true},
		"TeamChange": {false, true, true}, "AccountAdd": {false, false, true},
		// Not even an administrator, unless somebody said so.
		"DeviceSet": {},
	} {
		for i, p := range []team.Person{read, operate, administer} {
			if got := rights[name].allows(p) == nil; got != want[i] {
				t.Errorf("%s by a %s: %v", name, p.Role, got)
			}
		}
	}
	read.Writes = true
	if rights["DeviceSet"].allows(read) != nil {
		t.Error("who may write to a device may not")
	}
}

// What was typed for a DNS server is written down, and may be a page pasted with the password
// or the customer's number that is in its address.
func TestADNSServerIsWrittenDownWithoutWhatIsPrivate(t *testing.T) {
	q, err := json.Marshal(dnscheck.Request{Name: "a.example", Type: "A", Servers: []string{"1.1.1.1", "https://dns.example/private", "https://me:private@dns.example/private", "tls://me:private@dns.example"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := aboutDNS(nil, []json.RawMessage{q}); got != "a.example A @1.1.1.1, https://dns.example, dns.example, dns.example" {
		t.Errorf("%s", got)
	}
}
