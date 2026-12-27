// Command testrun runs the tests of the packages it is given as go test does, on a few
// more processes than the machine has processors, each with some tests of one package.
//
//	go run ./tools/testrun [-race] [-tags TAGS] [-run RE] [-also DIR] PACKAGES
//
// go test gives a package one process. The tests of a window are six hundred, one after the
// other since they share the process, and lasted alone long after every other package was done;
// cut in two by hand and run beside the rest, there were seven processes for the three
// processors of a Mac, and what a test waited for came late. Here everything is compiled once,
// then the processors are busy until there is nothing left.
//
// Nothing is run twice, and nothing that fails is tried again. What a process wrote is shown
// when it fails, and the slowest tests are listed at the end.
package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// unwatched are the packages the race detector is not compiled into with -race. They are
// others' and only compute, and the detector followed every byte they read: SQLite, which is C
// translated into Go, the hash of the passwords and what compresses were most of what the
// tests of a server took. What of ours calls them from two goroutines is still seen.
//
// None may hold a generic function: each package that uses one compiles a copy of it, the
// linker keeps any, and one compiled without the detector hides from it what sync.Map or
// atomic.Pointer order for the whole program. It then reports races there are not. So
// modernc.org/libc is not among them, nor what loads the fonts; main_test.go holds the list to
// that.
var unwatched = []string{
	"compress/flate",
	"modernc.org/sqlite/lib",
	"golang.org/x/crypto/argon2",
	"golang.org/x/crypto/blake2b",
	"github.com/go-text/typesetting/font/opentype",
	"github.com/go-text/typesetting/font/opentype/tables",
	"github.com/go-text/typesetting/harfbuzz",
	"github.com/go-text/typesetting/segmenter",
	"github.com/go-text/typesetting/shaping",
}

// binary is a package's tests, compiled.
type binary struct{ pkg, dir, file string }

// share is some of the tests of a package: one process.
type share struct {
	binary
	name  string
	tests []string
}

type done struct {
	share
	out  []byte
	took time.Duration
	err  error
}

func main() {
	race := flag.Bool("race", false, "with the race detector")
	tags := flag.String("tags", "", "the build tags")
	also := flag.String("also", "", "the folder of another module whose tests are run with them")
	only := flag.String("run", "", "of the tests, those whose name this matches")
	each := flag.Int("each", 25, "how many tests a process has at most")
	at := flag.Int("p", runtime.GOMAXPROCS(0)*3/2, "how many processes there are at once: more than there are processors, since tests wait")
	last := flag.Duration("timeout", 20*time.Minute, "how long a process may last")
	flag.Parse()
	var how []string
	if *tags != "" {
		how = append(how, "-tags="+*tags)
	}
	if err := run(build{list: how, test: watched(*race, how)}, *also, *only, *each, *at, *last, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "testrun:", err)
		os.Exit(1)
	}
}

// build is what go list and go test are told of how the tests are compiled.
type build struct{ list, test []string }

func watched(race bool, how []string) []string {
	if !race {
		return how
	}
	// The last that names a package is the one that counts, and -race comes before them all.
	how = append(slices.Clone(how), "-race")
	for _, pkg := range unwatched {
		how = append(how, "-gcflags="+pkg+"=-race=false")
	}
	return how
}

func run(how build, also, only string, each, at int, last time.Duration, packages []string) error {
	start := time.Now()
	if _, err := regexp.Compile(only); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "testrun")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	list, err := compile(".", dir, how, packages)
	if err != nil {
		return err
	}
	if also != "" {
		more, err := compile(also, dir, how, []string{"./..."})
		if err != nil {
			return err
		}
		list = append(list, more...)
	}
	shares, err := deal(list, only, each, at)
	if err != nil {
		return err
	}
	if len(shares) == 0 {
		return errors.New("no test to run")
	}
	fmt.Printf("%d packages compiled in %v; %d processes to run, %d at once\n", len(list), time.Since(start).Round(time.Second), len(shares), at)

	var failed []string
	var all []timed
	spent := map[string]time.Duration{}
	for d := range runAll(shares, at, last) {
		all = append(all, times(d)...)
		spent[d.pkg] += d.took
		if d.err == nil {
			fmt.Printf("ok  \t%s\t%.3fs\n", d.name, d.took.Seconds())
			continue
		}
		failed = append(failed, d.name)
		fmt.Printf("%s\nFAIL\t%s\t%.3fs: %v\n", told(d.out), d.name, d.took.Seconds(), d.err)
	}
	summary(all, spent)
	fmt.Printf("\n%d tests of %d packages in %v\n", len(all), len(list), time.Since(start).Round(time.Second))
	if len(failed) > 0 {
		return fmt.Errorf("failed: %s", strings.Join(failed, ", "))
	}
	return nil
}

// compile makes the tests of the packages of a module, all at once, and gives those that have
// some.
func compile(module, dir string, how build, packages []string) ([]binary, error) {
	args := append([]string{"list"}, how.list...)
	args = append(append(args, "-f", "{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}\t{{.Dir}}{{end}}"), packages...)
	out, err := command(module, args...).Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %w", err)
	}
	// go test names each after the last word of its package, and two of one name cannot be
	// written in one folder.
	var rounds []map[string]binary
	for line := range strings.Lines(string(out)) {
		pkg, at, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok {
			continue
		}
		name := pkg[strings.LastIndex(pkg, "/")+1:] + ".test"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		k := slices.IndexFunc(rounds, func(r map[string]binary) bool { _, there := r[name]; return !there })
		if k < 0 {
			k, rounds = len(rounds), append(rounds, map[string]binary{})
		}
		rounds[k][name] = binary{pkg: pkg, dir: at}
	}
	var made []binary
	for _, round := range rounds {
		into, err := os.MkdirTemp(dir, "made")
		if err != nil {
			return nil, err
		}
		// Without what a debugger reads, as go test makes those it runs itself.
		args := append(append([]string{"test", "-c", "-ldflags=-s -w"}, how.test...), "-o", into+string(filepath.Separator))
		for name, b := range round {
			b.file = filepath.Join(into, name)
			args, made = append(args, b.pkg), append(made, b)
		}
		c := command(module, args...)
		c.Stdout = os.Stdout
		if err := c.Run(); err != nil {
			return nil, fmt.Errorf("the tests do not compile: %w", err)
		}
	}
	return made, nil
}

func command(dir string, args ...string) *exec.Cmd {
	c := exec.Command("go", args...)
	c.Dir, c.Stderr = dir, os.Stderr
	return c
}

var aTest = regexp.MustCompile(`^(Test|Example|Fuzz)`)

// deal asks each binary for its tests, and makes the shares of them. The packages with the most tests go first: what is long and begins last is waited for alone.
func deal(list []binary, only string, each, at int) ([]share, error) {
	names := make([][]string, len(list))
	errs := make([]error, len(list))
	limit := make(chan struct{}, at)
	var all sync.WaitGroup
	for i, b := range list {
		all.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			c := exec.Command(b.file, "-test.list", cmp.Or(only, "."))
			c.Dir = b.dir
			out, err := c.Output()
			if err != nil {
				errs[i] = fmt.Errorf("the tests of %s cannot be listed: %w", b.pkg, err)
			}
			for line := range strings.Lines(string(out)) {
				if name := strings.TrimSpace(line); aTest.MatchString(name) {
					names[i] = append(names[i], name)
				}
			}
		})
	}
	all.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	var shares []share
	for i, b := range list {
		dealt := hands(names[i], each)
		for k, tests := range dealt {
			s := share{binary: b, name: b.pkg, tests: tests}
			if len(dealt) > 1 {
				s.name = fmt.Sprintf("%s [%d/%d]", b.pkg, k+1, len(dealt))
			}
			shares = append(shares, s)
		}
	}
	count := map[string]int{}
	for i, b := range list {
		count[b.pkg] = len(names[i])
	}
	slices.SortStableFunc(shares, func(a, b share) int {
		return cmp.Or(cmp.Compare(count[b.pkg], count[a.pkg]), cmp.Compare(a.pkg, b.pkg))
	})
	return shares, nil
}

// hands deals the tests in turn: those that follow each other in a file are often of one kind,
// and as long as each other.
func hands(tests []string, each int) [][]string {
	n := (len(tests) + each - 1) / each
	dealt := make([][]string, n)
	for i, name := range tests {
		dealt[i%n] = append(dealt[i%n], name)
	}
	return dealt
}

// runAll runs the shares, at of them at once, and gives each as it ends.
func runAll(shares []share, at int, last time.Duration) <-chan done {
	out, next := make(chan done), make(chan share)
	go func() {
		for _, s := range shares {
			next <- s
		}
		close(next)
	}()
	var all sync.WaitGroup
	for range at {
		all.Go(func() {
			for s := range next {
				out <- s.run(last)
			}
		})
	}
	go func() { all.Wait(); close(out) }()
	return out
}

func (s share) run(last time.Duration) done {
	// The binary ends by itself at last, saying what was running; a little later it is ended.
	ctx, stop := context.WithTimeout(context.Background(), last+time.Minute)
	defer stop()
	c := exec.CommandContext(ctx, s.file, "-test.v", "-test.paniconexit0", "-test.count=1", "-test.timeout="+last.String(),
		"-test.run=^("+strings.Join(s.tests, "|")+")$")
	c.Dir = s.dir
	c.WaitDelay = 10 * time.Second // for what a test leaves running with its output
	var said bytes.Buffer
	c.Stdout, c.Stderr = &said, &said
	start := time.Now()
	err := c.Run()
	d := done{share: s, out: said.Bytes(), took: time.Since(start), err: err}
	if n := len(times(d)); err == nil && n < len(s.tests) {
		d.err = fmt.Errorf("%d of its %d tests were run", n, len(s.tests))
	}
	return d
}

type timed struct {
	name string
	took time.Duration
}

// ended is a test that ended: one within a test is further to the right, and one that wrote
// something without a line's end has it before.
var ended = regexp.MustCompile(`(?m)(?:^|\S)--- (?:PASS|FAIL|SKIP): (\S+) \(([0-9.]+)s\)`)

// times are the tests a process ran, those within a test left out.
func times(d done) (list []timed) {
	for _, m := range ended.FindAllSubmatch(d.out, -1) {
		s, _ := strconv.ParseFloat(string(m[2]), 64)
		list = append(list, timed{d.pkg + " " + string(m[1]), time.Duration(s * float64(time.Second))})
	}
	return list
}

var passed = regexp.MustCompile(`^\s*(=== (RUN|PAUSE|CONT|NAME)|--- (PASS|SKIP):)`)

// told is what a process that failed wrote, without the tests that went well.
func told(out []byte) string {
	var b strings.Builder
	for line := range strings.Lines(string(out)) {
		if !passed.MatchString(line) {
			b.WriteString(line)
		}
	}
	return b.String()
}

// summary says where the time went.
func summary(all []timed, spent map[string]time.Duration) {
	var packages []timed
	for pkg, took := range spent {
		packages = append(packages, timed{pkg, took})
	}
	for title, list := range map[string][]timed{"packages": packages, "tests": all} {
		slices.SortFunc(list, func(a, b timed) int { return cmp.Compare(b.took, a.took) })
		fmt.Printf("\nthe longest %s:\n", title)
		for _, t := range list[:min(15, len(list))] {
			fmt.Printf("  %7.1fs  %s\n", t.took.Seconds(), t.name)
		}
	}
}
