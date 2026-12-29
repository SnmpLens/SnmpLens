package calc

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
)

func num(v float64) *float64 { return &v }

// readings answers a counter at 1.3.6.1 moving by 60 in 10 s, a gauge at
// 1.3.6.2, one at zero, a text and an object the device has not.
func readings(oid string) (Reading, bool) {
	r, ok := map[string]Reading{
		"1.3.6.1": {Value: num(1000), Delta: num(60), Rate: num(6)},
		"1.3.6.2": {Value: num(200)},
		"1.3.6.3": {Value: num(0)},
		"1.3.6.4": {},
		"1.3.6.5": {Err: "noSuchInstance"},
	}[oid]
	return r, ok
}

func TestAFormulaIsWorkedOut(t *testing.T) {
	for src, want := range map[string]float64{
		"1.3.6.1":                                1000,
		".1.3.6.1 + 0.5":                         1000.5,
		"1.3.6.1 + 1.3.6.2 * 2":                  1400,
		"(1.3.6.1 + 1.3.6.2) * 2":                2400,
		"1.3.6.1 - 1.3.6.2 - 100":                700,
		"1.3.6.1 / 1.3.6.2 / 5":                  1,
		"-1.3.6.2 + 1":                           -199,
		"2 * -(1.3.6.2 - 1)":                     -398,
		"rate(1.3.6.1) * 8":                      48,
		"delta( .1.3.6.1 )":                      60,
		"max(rate(1.3.6.1), 1.3.6.2)":            200,
		"max(max(1,2),3) * 1.3.6.2":              600,
		"1.3.6.3 / 1.3.6.2":                      0,
		"rate(1.3.6.1)*8/(1.3.6.2*1000000)*100 ": 48.0 / 200e6 * 100,
		"max(1.3.6.2)":                           200,
		"max(1.3.6.2, 1.3.6.1, 3)":               1000,
		"mean(1.3.6.1, 1.3.6.2)":                 600,
		"mean(1.3.6.1, 1.3.6.2, 300) - 1":        499,
		"1.3.6.1 / pow10(2) + 0 * 1.3.6.2":       10,
		"1.3.6.1 / pow10(1.3.6.3)":               1000,
		// No traffic is no error, and not a division by zero.
		"1.3.6.3 / max(1.3.6.3, 1) * 100": 0,
	} {
		f, err := Parse(src)
		if err != nil {
			t.Errorf("%s: %v", src, err)
			continue
		}
		got, ok, err := f.Eval(readings)
		if err != nil || !ok || math.Abs(got-want) > 1e-9 {
			t.Errorf("%s = %v, %v, %v; want %v", src, got, ok, err, want)
		}
	}
}

// Waiting for a second round is neither a failure nor zero, and what is
// missing is named even then.
func TestNoValueIsSaidToBeNoValue(t *testing.T) {
	for src, want := range map[string]string{
		"rate(1.3.6.2)":              "",
		"delta(1.3.6.2) + 1":         "",
		"rate(1.3.6.2) / 1.3.6.3":    "",
		"rate(1.3.6.2) + 1.3.6.5":    "1.3.6.5: noSuchInstance",
		"1.3.6.2 + 1.3.6.4":          "1.3.6.4 is not a number",
		"1.3.6.2 + 1.3.6.9":          "1.3.6.9 was not read",
		"1.3.6.1 / 1.3.6.3":          DividesByZero,
		"1.3.6.1 / (1.3.6.2 - 200)":  DividesByZero,
		"max(1, 1.3.6.1 / 1.3.6.3 )": DividesByZero,
	} {
		f, err := Parse(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		v, ok, err := f.Eval(readings)
		said := ""
		if err != nil {
			said = err.Error()
		}
		if ok || v != 0 || said != want {
			t.Errorf("%s = %v, %v, %q; want no value and %q", src, v, ok, said, want)
		}
	}
	for text, want := range map[string]bool{
		"1.3.6.5: noSuchInstance": true, "1.3.6.5: noSuchObject": true, DividesByZero: true,
		"1.3.6.5: request timeout (after 1 retries)": false, "1.3.6.4 is not a number": false, "": false,
	} {
		if Unavailable(text) != want {
			t.Errorf("Unavailable(%q) = %v", text, !want)
		}
	}
}

func TestAFormulaIsRefused(t *testing.T) {
	many := func(n int) string {
		oids := make([]string, n)
		for i := range oids {
			oids[i] = fmt.Sprintf("1.3.6.%d", i)
		}
		return strings.Join(oids, "+")
	}
	for src, want := range map[string]string{
		"":                                   ErrEmpty,
		"  \n":                               ErrEmpty,
		strings.Repeat("1+", MaxLen/2) + "1": ErrTooLong,
		many(MaxOIDs + 1):                    ErrTooManyOIDs,
		"1 + 2":                              ErrNoOID,
		"1.3.6.1 +":                          ErrIncomplete,
		"(1.3.6.1":                           ErrIncomplete,
		"max(1.3.6.1, 2":                     ErrIncomplete,
		"1.3.6.1)":                           ErrUnexpected,
		"1.3.6.1 1.3.6.2":                    ErrUnexpected,
		"max()":                              ErrUnexpected,
		"mean(1.3.6.1,)":                     ErrUnexpected,
		"pow10(1.3.6.1, 2)":                  ErrUnexpected,
		"* 1.3.6.1":                          ErrUnexpected,
		"1.3.6.1 % 2":                        ErrUnexpected,
		"1.3.6.1 + é":                        ErrUnexpected,
		"1.3.6.1 + 1,5":                      ErrUnexpected,
		"1.3..6":                             ErrNotAnOID,
		"1.3.6.":                             ErrNotAnOID,
		"3.3.6.1":                            ErrNotAnOID,
		"1.3.6.4294967296":                   ErrNotAnOID,
		"1.3.6.1 + .":                        ErrNotAnOID,
		"ifInOctets.3 * 8":                   ErrName,
		"rate(ifInOctets.3)":                 ErrName,
		"min(1.3.6.1, 2)":                    ErrUnknownFunction,
		"rate(1.3.6.1 + 1.3.6.2)":            ErrNeedsOID,
		"delta(5)":                           ErrNeedsOID,
		"rate()":                             ErrNeedsOID,
		"rate(1.3.6.{#})":                    ErrNotAnOID,
	} {
		_, err := Parse(src)
		var e *Error
		if !errors.As(err, &e) || e.Code != want {
			t.Errorf("%.40q: %v; want %s", src, err, want)
			continue
		}
		if e.Error() == "" || strings.Contains(e.Error(), `""`) {
			t.Errorf("%.40q says %q", src, e.Error())
		}
	}
	if f, err := Parse(many(MaxOIDs) + "+1.3.6.0"); err != nil || len(f.OIDs()) != MaxOIDs {
		t.Errorf("an object read twice counted twice: %v", err)
	}
}

func TestNamesBecomeOIDsAndBack(t *testing.T) {
	oids := map[string]string{"ifHCInOctets.3": "1.3.6.1.2.1.31.1.1.1.6.3", "IF-MIB::ifHighSpeed.3": ".1.3.6.1.2.1.31.1.1.1.15.3"}
	lookup := func(n string) (string, bool) { o, ok := oids[n]; return o, ok }
	got, err := Resolve("rate(ifHCInOctets.3)*8 / (IF-MIB::ifHighSpeed.3 * 1000000) - 1.3.6.1", lookup)
	const want = "rate(1.3.6.1.2.1.31.1.1.1.6.3)*8 / (1.3.6.1.2.1.31.1.1.1.15.3 * 1000000) - 1.3.6.1"
	if err != nil || got != want {
		t.Fatalf("Resolve = %q, %v", got, err)
	}
	// A hyphen between two objects takes one from the other.
	if got, err = Resolve("ifHCInOctets.3-ifHCInOctets.3", lookup); err != nil || strings.Count(got, "-") != 1 {
		t.Errorf("Resolve = %q, %v", got, err)
	}
	var e *Error
	if _, err = Resolve("ifHCInOctets.4 + 1", lookup); !errors.As(err, &e) || e.Code != ErrName || e.Args["value"] != "ifHCInOctets.4" {
		t.Errorf("an unknown name: %v", err)
	}
	f, err := Parse(want)
	if err != nil {
		t.Fatal(err)
	}
	shown := f.Show(func(oid string) string {
		if strings.HasSuffix(oid, ".6.3") {
			return "ifHCInOctets.3"
		}
		return oid
	})
	if shown != "rate(ifHCInOctets.3)*8 / (1.3.6.1.2.1.31.1.1.1.15.3 * 1000000) - 1.3.6.1" {
		t.Errorf("Show = %q", shown)
	}
}

func TestATemplateIsReadForWhatItIs(t *testing.T) {
	f, err := ParseTemplate("rate(1.3.6.1.{#}) / 1.3.6.2.{#}.4 + 1.3.6.3")
	if err != nil || strings.Join(f.OIDs(), " ") != "1.3.6.1.{#} 1.3.6.2.{#}.4 1.3.6.3" {
		t.Fatalf("%v, %v", f.OIDs(), err)
	}
	var e *Error
	if _, err := ParseTemplate("1.3.6.1 + {#}"); !errors.As(err, &e) || e.Code != ErrUnexpected || e.Args["at"] != "11" {
		t.Errorf("an instance alone: %v", err)
	}
	if _, err := ParseTemplate("5.3.6.{#}"); !errors.As(err, &e) || e.Code != ErrNotAnOID || e.Args["value"] != "5.3.6.{#}" {
		t.Errorf("a template that is no OID: %v", err)
	}
}

func TestAKeyIsTheFormulas(t *testing.T) {
	a, b := Key("rate(1.3.6.{#}) * 8", "3"), Key("rate(1.3.6.{#})*8", "3")
	if a != b || !IsKey(a) || !strings.HasSuffix(a, ".3") {
		t.Errorf("keys %q and %q", a, b)
	}
	if a == Key("rate(1.3.6.{#})*9", "3") || a == Key("rate(1.3.6.{#})*8", "4") {
		t.Error("two values share a key")
	}
	if IsKey("1.3.6.1") {
		t.Error("an OID is taken for a key")
	}
}

// Whatever a file holds, reading it ends in a formula or a reason, and a
// formula that was read can be worked out.
func FuzzParse(f *testing.F) {
	for _, s := range []string{"rate(1.3.6.1) * 8", "max(1.3.6.1, -(2))", "((((", "1.3.6.1/0", ".", "é", "a::b.1.2"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		p, err := Parse(src)
		if err != nil {
			var e *Error
			if !errors.As(err, &e) {
				t.Fatalf("%q: %v is not an *Error", src, err)
			}
			return
		}
		if v, ok, err := p.Eval(func(string) (Reading, bool) { return Reading{Value: num(2), Delta: num(1), Rate: num(3)}, true }); ok && (err != nil || math.IsNaN(v) || math.IsInf(v, 0)) {
			t.Fatalf("%q = %v, %v", src, v, err)
		}
		if got := p.Show(func(o string) string { return o }); len(got) > len(src) {
			t.Fatalf("%q is shown as %q", src, got)
		}
	})
}

func TestAFormulaIsWrittenForAllTheRows(t *testing.T) {
	for template, want := range map[string]string{
		"mean(1.3.6.2.{#})":                              "mean(1.3.6.2.1, 1.3.6.2.7.9)",
		"100 - mean( 1.3.6.2.{#} ) * 2":                  "100 - mean(1.3.6.2.1, 1.3.6.2.7.9) * 2",
		"max(1.3.6.2.{#} / (1.3.6.3.{#} + 1), 5)":        "max(1.3.6.2.1 / (1.3.6.3.1 + 1), 1.3.6.2.7.9 / (1.3.6.3.7.9 + 1), 5)",
		"max(mean(1.3.6.2.{#}), 1.3.6.4.0) + 1":          "max(mean(1.3.6.2.1, 1.3.6.2.7.9), 1.3.6.4.0) + 1",
		"max(1.3.6.4.0, 2) / max(1.3.6.2.{#})":           "max(1.3.6.4.0, 2) / max(1.3.6.2.1, 1.3.6.2.7.9)",
		"max(1.3.6.4.0, max(1, 1.3.6.2.{#}))":            "max(1.3.6.4.0, max(1, 1.3.6.2.1, 1.3.6.2.7.9))",
		"mean(1.3.6.2.{#} / pow10(1.3.6.3.{#})) ":        "mean(1.3.6.2.1 / pow10(1.3.6.3.1), 1.3.6.2.7.9 / pow10(1.3.6.3.7.9))",
		"1.3.6.2.{#} / max(1.3.6.2.{#})":                 "1.3.6.2.{#} / max(1.3.6.2.1, 1.3.6.2.7.9)",
		"rate(1.3.6.4.0)":                                "rate(1.3.6.4.0)",
		"(1.3.6.4.0)*(max(rate(1.3.6.2.{#}))-(1.3.6.9))": "(1.3.6.4.0)*(max(rate(1.3.6.2.1), rate(1.3.6.2.7.9))-(1.3.6.9))",
	} {
		got, err := Together(template, []string{"1", "7.9"})
		if err != nil || got != want {
			t.Errorf("%s\n is %s, %v\nwant %s", template, got, err, want)
			continue
		}
		if _, err := Parse(got); err != nil && !strings.Contains(got, Instance) {
			t.Errorf("%s: %v", got, err)
		}
	}
	if _, err := Together("mean(1.3.6.2.{#}", nil); err == nil {
		t.Error("a formula that is none was written")
	}
}
