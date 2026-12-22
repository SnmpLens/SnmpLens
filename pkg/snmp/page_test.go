package snmp

import (
	"context"
	"errors"
	"strings"
	"testing"

	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
)

func pageRequest(d *simtest.Device, version, oid string) SnmpRequest {
	return SnmpRequest{Targets: []string{d.Target()}, OID: oid, Community: "public", Version: version, Timeout: 5, Retries: 1}
}

const ifEntry = "1.3.6.1.2.1.2.2.1"

// Read a page at a time, a subtree is the walk: nothing twice, nothing missed.
func TestAWalkReadInPagesIsTheWalk(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Model: "cisco-catalyst-24", Versions: []string{"v1", "v2c"}})
	c := NewClient()
	for _, version := range []string{"v1", "v2c"} {
		req := pageRequest(d, version, "1.3.6.1.2.1.2")
		whole, more, err := c.WalkPage(context.Background(), req, "", 100000)
		if err != nil || more || len(whole) < 100 {
			t.Fatalf("%s: the walk: %d objects, more=%v, %v", version, len(whole), more, err)
		}
		var got []string
		after := ""
		for {
			page, more, err := c.WalkPage(context.Background(), req, after, 37)
			if err != nil {
				t.Fatalf("%s: a page: %v", version, err)
			}
			for _, r := range page {
				got = append(got, r.Oid)
			}
			if !more {
				break
			}
			if len(page) != 37 {
				t.Fatalf("%s: a page that is not the last holds %d", version, len(page))
			}
			after = page[len(page)-1].Oid
		}
		if len(got) != len(whole) {
			t.Fatalf("%s: the pages hold %d objects, the walk %d", version, len(got), len(whole))
		}
		for i := range got {
			if got[i] != whole[i].Oid {
				t.Fatalf("%s: object %d is %s in the pages and %s in the walk", version, i, got[i], whole[i].Oid)
			}
		}
	}
}

func TestAPageResumedElsewhereIsRefused(t *testing.T) {
	d := simtest.Start(t, simulator.Device{})
	_, _, err := NewClient().WalkPage(context.Background(), pageRequest(d, "v2c", "1.3.6.1.2.1.2"), "1.3.6.1.2.1.1.1.0", 10)
	if err == nil || !strings.Contains(err.Error(), "is not under") {
		t.Fatalf("resuming outside the subtree: %v", err)
	}
}

// The rows are whole from the first page, whatever the version, and the pages
// together are the table.
func TestATableIsReadByRows(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Model: "cisco-catalyst-24", Versions: []string{"v1", "v2c"}})
	c := NewClient()
	var columns []string
	for _, n := range []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "13", "14"} {
		columns = append(columns, ifEntry+"."+n)
	}
	walked, _, err := c.WalkPage(context.Background(), pageRequest(d, "v2c", ifEntry+".1"), "", 1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"v1", "v2c"} {
		var instances []string
		after := ""
		for {
			rows, more, err := c.TableRows(context.Background(), pageRequest(d, version, ""), columns, after, 7)
			if err != nil {
				t.Fatalf("%s: %v", version, err)
			}
			for _, r := range rows {
				if len(r.Cells) != len(columns) {
					t.Errorf("%s: row %s has %d cells of %d", version, r.Instance, len(r.Cells), len(columns))
				}
				instances = append(instances, r.Instance)
			}
			if !more {
				break
			}
			after = rows[len(rows)-1].Instance
		}
		if len(instances) != len(walked) {
			t.Fatalf("%s: %d rows, ifIndex has %d", version, len(instances), len(walked))
		}
		for i, r := range walked {
			if want := strings.TrimPrefix(r.Oid, "."+ifEntry+".1."); instances[i] != want {
				t.Errorf("%s: row %d is %s, want %s", version, i, instances[i], want)
			}
		}
	}
}

// A column with no value in some rows leaves a hole in them, and the cells of
// the rows after it stay in theirs.
func TestAColumnWithHolesDoesNotShiftTheRows(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Model: "cisco-catalyst-24"})
	c := NewClient()
	// dot1dBasePortIfIndex has only the bridge's ports; ifIndex has them all.
	columns := []string{ifEntry + ".1", "1.3.6.1.2.1.17.1.4.1.2"}
	rows, _, err := c.TableRows(context.Background(), pageRequest(d, "v2c", ""), columns, "", 1000)
	if err != nil {
		t.Fatal(err)
	}
	holes := 0
	for _, r := range rows {
		for col, cell := range r.Cells {
			if cell.Oid != "."+col+"."+r.Instance {
				t.Errorf("row %s holds %s under column %s", r.Instance, cell.Oid, col)
			}
		}
		if len(r.Cells) == 1 {
			holes++
		}
	}
	if holes == 0 {
		t.Fatal("no row has a hole: the test checks nothing")
	}
}

func TestAPageStopsWithItsContext(t *testing.T) {
	d := simtest.Start(t, simulator.Device{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := NewClient().WalkPage(ctx, pageRequest(d, "v2c", "1.3.6.1.2.1"), "", 10); !errors.Is(err, context.Canceled) {
		t.Errorf("a walk: %v", err)
	}
	if _, _, err := NewClient().TableRows(ctx, pageRequest(d, "v2c", ""), []string{ifEntry + ".1"}, "", 10); !errors.Is(err, context.Canceled) {
		t.Errorf("a table: %v", err)
	}
}

// A device that refuses is an error, never a table with nothing in it.
func TestARefusedPageIsAnError(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Versions: []string{"v3"}, Users: []simulator.User{{
		Name: "ops", SecLevel: "AuthPriv", AuthProto: "SHA", AuthPass: "auth-secret-1", PrivProto: "AES", PrivPass: "priv-secret-1",
	}}})
	req := SnmpRequest{Targets: []string{d.Target()}, OID: "1.3.6.1.2.1.2", Version: "v3", Timeout: 2,
		V3: V3Params{User: "ops", SecLevel: "AuthNoPriv", AuthProto: "SHA", AuthPass: "auth-secret-1"}}
	if _, _, err := NewClient().TableRows(context.Background(), req, []string{ifEntry + ".1"}, "", 10); err == nil {
		t.Error("a table refused came back empty and without an error")
	}
}
