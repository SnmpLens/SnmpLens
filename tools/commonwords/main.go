// Command commonwords writes internal/accounts/common.bin, by which a password that anybody
// would think of is known for one:
//
//	go run ./tools/commonwords LIST...
//
// The lists are those of SecLists (github.com/danielmiessler/SecLists, MIT licence, Copyright
// (c) 2018 Daniel Miessler), under Passwords/Common-Credentials: the most used passwords
// first, one a line. Those there now come from xato-net-10-million-passwords-1000000.txt and
// Pwdb_top-1000000.txt, in that order, as they were on 2026-12-26.
//
// What is written is not the passwords, which were somebody's, but the beginning of the
// SHA-256 of each: enough to know one that is shown, and nothing to read.
package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"strings"

	"SnmpLens/internal/accounts"
)

const (
	// words is how many of the first of the first list are read for the words people make
	// passwords of, whatever digits they put around them.
	words = 50_000
	// whole is how long one is to be kept as it is: a shorter one is no password here.
	whole = accounts.MinPassword
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./tools/commonwords LIST...")
		os.Exit(2)
	}
	seen := map[string]bool{}
	for i, path := range os.Args[1:] {
		raw, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		lines := bufio.NewScanner(bytes.NewReader(raw))
		for n := 0; lines.Scan(); n++ {
			p := strings.ToLower(strings.TrimSpace(lines.Text()))
			if len(p) >= whole {
				seen[p] = true
			}
			if i == 0 && n < words {
				if w := strings.Trim(p, "0123456789!@#$%^&*()-_=+.,;:?/ "); len(w) >= accounts.ShortestWord && len(w) <= accounts.LongestWord {
					seen[w] = true
				}
			}
		}
	}
	list := make([]string, 0, len(seen))
	for w := range seen {
		list = append(list, w)
	}
	out := accounts.PackWords(list)
	if err := os.WriteFile("internal/accounts/common.bin", out, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("%d words, %d bytes\n", len(list), len(out))
}
