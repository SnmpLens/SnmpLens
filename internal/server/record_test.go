package server

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func everything(Done) bool { return true }

func TestTheRecordIsReadTheNewestFirst(t *testing.T) {
	r := OpenRecord(t.TempDir())
	defer r.Close()
	at := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	for i := range 6 {
		d := Done{At: at.Add(time.Duration(i) * time.Minute), Who: "alice", What: "x", About: fmt.Sprint(i)}
		if i%2 == 0 {
			r.Add(d)
		} else {
			r.TurnedAway(d)
		}
	}
	list, err := r.Newest(4, everything)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range list {
		got = append(got, d.About)
	}
	if strings.Join(got, "") != "5432" {
		t.Errorf("%v", got)
	}
	if list, _ = r.Newest(4, func(d Done) bool { return d.About == "0" }); len(list) != 1 || !list[0].At.Equal(at) {
		t.Errorf("what is looked for: %+v", list)
	}
}

// Guessing passwords for days does not have the record forget who did what, and none of
// it grows for ever.
func TestTheRecordIsBounded(t *testing.T) {
	was := maxRecord
	defer func() { maxRecord = was }()
	maxRecord = 100 << 10
	dir := t.TempDir()
	r := OpenRecord(dir)
	defer r.Close()
	r.Add(Done{Who: "alice", What: "session.delete", About: "the one that is looked for"})
	long := strings.Repeat("é", 10*maxAbout)
	for range (keptRecords + 3) * maxRecord / maxAbout / 2 {
		r.TurnedAway(Done{Who: "nobody", What: didSignIn, About: long})
	}
	var size int64
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range list {
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		size += info.Size()
		if info.Mode().Perm()&0o077 != 0 && !strings.Contains(os.Getenv("OS"), "Windows") {
			t.Errorf("%s may be read by others", e.Name())
		}
	}
	if most := int64(keptRecords+1) * (maxRecord + 4<<10); size > most+1<<10 || len(list) != keptRecords+2 {
		t.Errorf("%d bytes in %d files", size, len(list))
	}
	found, err := r.Newest(10, func(d Done) bool { return d.What == "session.delete" })
	if err != nil || len(found) != 1 || found[0].About != "the one that is looked for" {
		t.Errorf("%+v, %v", found, err)
	}
}
