// Command testrun runs the tests of the packages it is given as go test does, on as many
// processes as the machine has processors and no more, each with a few tests of one package.
//
//	go run ./tools/testrun [-flags "BUILD FLAGS"] [-also DIR] [-run RE] PACKAGES
//
// go test gives a package one process. The tests of a window are six hundred, one after the
// other since they share the process, and lasted alone long after every other package was done;
// cut in two by hand and run beside the rest, there were seven processes for the three
// processors of a Mac, and what a test waited for came late. Here everything is compiled once,
// then the processors are always busy and never shared.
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
	flags := flag.String("flags", "", "what go test is given to compile them: tags, -race")
	also := flag.String("also", "", "the folder of another module whose tests are run with them")
	only := flag.String("run", "", "of the tests, those whose name this matches")
	each := flag.Int("each", 25, "how many tests a process has at most")
	at := flag.Int("p", runtime.GOMAXPROCS(0), "how many processes there are at once")
	last := flag.Duration("timeout", 20*time.Minute, "how long a process may last")
	flag.Parse()
	if err := run(strings.Fields(*flags), *also, *only, *each, *at, *last, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "testrun:", err)
		os.Exit(1)
	}
}

func run(flags []string, also, only string, each, at int, last time.Duration, packages []string) error {
	start := time.Now()
	if _, err := regexp.Compile(only); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "testrun")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	list, err := compile(".", dir, flags, packages)
	if err != nil {
		return err
	}
	if also != "" {
		more, err := compile(also, dir, flags, []string{"./..."})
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
func compile(module, dir string, flags, packages []string) ([]binary, error) {
	args := append([]string{"list"}, tagsOf(flags)...)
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
		args := append(append([]string{"test", "-c"}, flags...), "-o", into+string(filepath.Separator))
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

// tagsOf are the flags go list has a use for.
func tagsOf(flags []string) (tags []string) {
	for i, f := range flags {
		if f == "-tags" && i+1 < len(flags) {
			tags = append(tags, f, flags[i+1])
		} else if strings.HasPrefix(f, "-tags=") {
			tags = append(tags, f)
		}
	}
	return tags
}

var aTest = regexp.MustCompile(`^(Test|Example|Fuzz)`)

// deal asks each binary for its tests, and makes the shares of them. The tests that follow each
// other in a file are often of one kind and as long as each other, so they are dealt in turn.
// The packages with the most tests go first: what is long and begins last is waited for alone.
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
		n := (len(names[i]) + each - 1) / each
		for k := range n {
			s := share{binary: b, name: b.pkg}
			if n > 1 {
				s.name = fmt.Sprintf("%s [%d/%d]", b.pkg, k+1, n)
			}
			for j := k; j < len(names[i]); j += n {
				s.tests = append(s.tests, names[i][j])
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
