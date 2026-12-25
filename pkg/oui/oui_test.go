package oui

import (
	"slices"
	"strings"
	"testing"
)

func TestTheMakerOfACard(t *testing.T) {
	for mac, want := range map[string]string{
		"00:50:56:12:34:56": "VMware, Inc.",
		"00-0c-29-aa-bb-cc": "VMware, Inc.",
		"b827.ebaa.bbcc":    "Raspberry Pi Foundation",
		"BC:24:11:00:00:01": "Proxmox Server Solutions GmbH",
		"8c:1f:64:af:a0:01": "DATA ELECTRONIC DEVICES, INC", // of a block divided in 4096
		"8c:1f:64":          "",
		"02:50:56:12:34:56": "", // made up
		"52:54:00:12:34:56": "",
		"nothing of a card": "",
		"":                  "",
	} {
		if got := Maker(mac); got != want {
			t.Errorf("%s: %q, want %q", mac, got, want)
		}
	}
	if !Made("52:54:00:12:34:56") || Made("00:50:56:12:34:56") || Made("") {
		t.Error("which are made up")
	}
}

// The search is by halves, over the order the file is in.
func TestTheTableIsInOrder(t *testing.T) {
	table := parse(data)
	if len(table.keys) < 45_000 || !slices.IsSorted(table.keys) || len(slices.Compact(slices.Clone(table.keys))) != len(table.keys) {
		t.Fatalf("%d prefixes, in order %v", len(table.keys), slices.IsSorted(table.keys))
	}
	if n := strings.Count(data, "\n") - 6; n != len(table.keys) {
		t.Errorf("%d lines give %d prefixes", n, len(table.keys))
	}
	for _, name := range table.names {
		if strings.TrimSpace(name) != name || name == "" {
			t.Errorf("a name is %q", name)
		}
	}
}
