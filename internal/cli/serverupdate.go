package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"SnmpLens/internal/server"
	"SnmpLens/internal/sysvc"
	"SnmpLens/pkg/updater"
)

// "SnmpLens server update" (design/updates.md): the packages the windows take from the server,
// then the program of the one this computer runs as a service, which is put back when what
// takes its place does not answer.

// runningServer is the server an update is for.
type runningServer struct {
	server.Place
	// service says that it is the one this computer runs as a service, whose program is exe,
	// came by, and is of version is.
	service bool
	exe, is string
	by      sysvc.Owner
}

func (c *serverCommand) running() (r runningServer, err error) {
	r.is = updater.Version
	if r.Place, err = c.where(); err != nil {
		return r, err
	}
	if r.service = r.Dir == sysvc.ServerDir(); !r.service {
		return r, nil
	}
	r.exe = sysvc.ServerProgram()
	r.by, r.is = sysvc.OwnerOf(r.exe), sysvc.VersionOf(r.exe)
	return r, nil
}

// asset is the package of a release it is updated with, "" when it is not by this command.
func (r runningServer) asset() string {
	if !r.service || r.by.Package != "" && r.by.Package != "snmplens" {
		return ""
	}
	return updater.ServerPackage(r.by.Manager, r.by.Manager == "" && sysvc.ServerAlone(r.exe), runtime.GOARCH)
}

func (c *serverCommand) update(file string) error {
	if c.back {
		if file != "" {
			return fmt.Errorf("--back takes no file; %w", errUsage)
		}
		return c.updateBack()
	}
	ctx, stop := interruptible()
	defer stop()
	if c.look {
		return stopped(c.updateLook(ctx, file))
	}
	r, err := c.running()
	if err != nil {
		return err
	}
	if r.service {
		done, err := sysvc.BeginUpdate()
		if err != nil {
			return err
		}
		defer done()
	}
	b, end, err := c.release(ctx, r, file)
	if err != nil || b == nil {
		return stopped(err)
	}
	defer end()
	if !r.service {
		if err := asOwner(r.Dir); err != nil {
			return err
		}
	}
	if updater.Newer(r.is, b.Version) {
		return fmt.Errorf("this is SnmpLens %s, and the server runs %s, which is later: server update --back goes back to the one before the last update", b.Version, r.is)
	}
	asset := r.asset()
	if updater.SameVersion(r.is, b.Version) {
		asset = ""
	}
	if err := c.takes(ctx, r, b, asset); err != nil {
		return stopped(err)
	}
	fmt.Fprintf(c.out, "The packages of the windows are kept: the server gives them those once it runs %s.\n", b.Version)
	switch {
	case updater.SameVersion(r.is, b.Version):
		fmt.Fprintln(c.out, "The server runs this version already.")
		return nil
	case asset == "":
		fmt.Fprintln(c.out, r.byHand(b.Version))
		return nil
	}
	defer os.Remove(filepath.Join(sysvc.UpdateDir, asset))
	return c.replace(r, b.Version, filepath.Join(sysvc.UpdateDir, asset))
}

// byHand says how the program of a server is updated that this command leaves as it is.
func (r runningServer) byHand(version string) string {
	switch {
	case r.service && r.by.Package == "":
		return fmt.Sprintf("A release has no program for this computer: put that of %s in the place of %s, and run its server install.", version, r.exe)
	case r.service:
		return fmt.Sprintf("Its program, %s, is of the package %s, which %s updates: do that, and it runs %s.", r.exe, r.by.Package, r.by.Manager, version)
	case inContainer():
		return fmt.Sprintf("Its program is the image's: load %s, which is in the same file, with docker load, and start it again.", updater.ServerImage(runtime.GOARCH))
	}
	return fmt.Sprintf("Its program is replaced by this command where a computer runs it as a service, and not here: stop it, put that of %s in its place, and start it again.", version)
}

func inContainer() bool {
	for _, says := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(says); err == nil {
			return true
		}
	}
	return os.Getenv("KUBERNETES_SERVICE_HOST") != "" || os.Getpid() == 1
}

// release begins to read the file of a release: one that was carried here, "-" for the
// standard input, or the latest there is, nil when the server runs that one and has all of it.
func (c *serverCommand) release(ctx context.Context, r runningServer, file string) (b *updater.Bundle, end func(), err error) {
	var from io.ReadCloser
	size, published := int64(-1), ""
	switch file {
	case "":
		src := updater.NewService("SnmpLens", "SnmpLens").Published("")
		latest, err := src.Latest(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("%w. Without the Internet, bring %s of a release here, and name it", err, updater.BundleFile)
		}
		if has, _ := r.Packages(ctx, latest.Version); !updater.Newer(latest.Version, r.is) && len(has.Files) > 0 {
			fmt.Fprintf(c.out, "The server runs %s, and the latest is %s: there is nothing to do.\n", r.is, latest.Version)
			return nil, nil, nil
		}
		if !slices.Contains(latest.Files, updater.BundleFile) {
			return nil, nil, fmt.Errorf("%s has no %s", latest.Version, updater.BundleFile)
		}
		published = latest.Version
		fmt.Fprintf(c.out, "Downloading SnmpLens %s...\n", published)
		if from, size, err = src.Open(ctx, updater.BundleFile); err != nil {
			return nil, nil, err
		}
	case "-":
		from = io.NopCloser(c.in)
	default:
		f, err := os.Open(file)
		if err != nil {
			return nil, nil, err
		}
		from = f
		if at, err := f.Stat(); err == nil {
			size = at.Size()
		}
	}
	b, err = updater.ReadBundle(c.watched(from, size))
	if err == nil && published != "" && !updater.SameVersion(b.Version, published) {
		err = fmt.Errorf("what was downloaded as %s is %s", published, b.Version)
	}
	if err != nil {
		from.Close()
		return nil, nil, err
	}
	fmt.Fprintf(c.out, "SnmpLens %s, signed by us.\n", b.Version)
	return b, func() { from.Close() }, nil
}

// watched says to whoever reads how much of a file was read, now and then.
func (c *serverCommand) watched(from io.Reader, octets int64) io.Reader {
	if !c.read || octets <= 0 {
		return from
	}
	all := size(octets)
	return &watched{Reader: from, next: time.Now().Add(3 * time.Second), say: func(done int64) {
		fmt.Fprintf(c.out, "%d%% of %s\n", done*100/octets, all)
	}}
}

type watched struct {
	io.Reader
	done int64
	next time.Time
	say  func(done int64)
}

func (w *watched) Read(b []byte) (int, error) {
	n, err := w.Reader.Read(b)
	if w.done += int64(n); time.Now().After(w.next) {
		w.say(w.done)
		w.next = time.Now().Add(3 * time.Second)
	}
	return n, err
}

// takes reads all of a release: what is for the windows is kept where the server gives it from,
// and the package its own program comes in where root alone reaches it. Nothing is changed
// before all of it is known to be ours.
func (c *serverCommand) takes(ctx context.Context, r runningServer, b *updater.Bundle, asset string) error {
	keeping, err := r.Keep(b.List)
	if err != nil {
		return err
	}
	defer keeping.Drop()
	found := asset == ""
	if err := b.Each(ctx, func(name string, _ int64, from io.Reader) error {
		if name == asset {
			// Never by way of the server's directory, where its account may change it.
			found = true
			at := filepath.Join(sysvc.UpdateDir, name)
			if err := updater.WriteWhole(at, from); err != nil || !updater.ForWindows(name) {
				return err
			}
			f, err := os.Open(at)
			if err != nil {
				return err
			}
			defer f.Close()
			from = f
		}
		if !updater.ForWindows(name) {
			return nil
		}
		return keeping.Take(name, from)
	}); err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("it has no %s, by which %s is updated", asset, r.exe)
	}
	return keeping.Done(r.is)
}

// replace has the server run a new program, and the one there was again when that one does not
// answer.
func (c *serverCommand) replace(r runningServer, version, file string) error {
	had, err := r.Steps(context.Background())
	if err != nil {
		return fmt.Errorf("the database cannot be read, and nothing is changed: %w", err)
	}
	was := sysvc.Before{Version: r.is, Program: r.exe, Steps: had}
	if err := sysvc.KeepBefore(was); err != nil {
		return err
	}
	// From here on it goes to its end: a terminal that is closed would leave no server.
	signal.Ignore(os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGPIPE)
	fmt.Fprintf(c.out, "The server stops, and starts as %s...\n", version)
	if err = sysvc.StopServer(); err == nil {
		if err = sysvc.PutProgram(r.exe, r.by, file); err == nil {
			err = c.starts(r.exe)
		}
	}
	if err == nil {
		fmt.Fprintf(c.out, "The server runs SnmpLens %s, and answers. Windows of another version are offered it.\n", version)
		return nil
	}
	if !errors.Is(err, errSaid) {
		fmt.Fprintln(c.errs, "SnmpLens:", err)
	}
	fmt.Fprintf(c.errs, "SnmpLens %s does not run here. Putting %s back...\n", version, was.Version)
	if back := c.goesBack(r, version, was, true); errors.Is(back, errSaid) {
		return fmt.Errorf("the server does not run: its program is that of %s again, which does not answer either", was.Version)
	} else if back != nil {
		return fmt.Errorf("the server does not run, and %s could not be put back: %w", was.Version, back)
	}
	return fmt.Errorf("the server runs %s again, as before this command", was.Version)
}

// starts has a program install itself as the service: what a new version changes of that is its
// own to say, as what goes wrong is, and it waits until the server answers.
func (c *serverCommand) starts(exe string) error {
	run := exec.Command(exe, "server", "install")
	run.Env = slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "SNMPLENS_") })
	run.Stdout, run.Stderr = io.Discard, c.errs
	err := run.Run()
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
		return errSaid
	}
	return err
}

// goesBack has the program there was run again in the place of version, on the database as it
// can use it: copied allows what was done since to be lost.
func (c *serverCommand) goesBack(r runningServer, version string, was sysvc.Before, copied bool) error {
	if err := sysvc.StopServer(); err != nil {
		return err
	}
	put, err := r.GoBack(context.Background(), was.Steps, copied)
	if err != nil && !errors.Is(err, server.ErrByHand) {
		return err
	}
	if put {
		fmt.Fprintln(c.out, "Its database holds again what it did before the update.")
	}
	if err := errors.Join(err, sysvc.PutBack(was)); err != nil {
		return err
	}
	if err := r.ForgetPackages(version); err != nil {
		fmt.Fprintf(c.errs, "The packages of %s are still there: %v\n", version, err)
	}
	return c.starts(r.exe)
}

// updateBack is "server update --back".
func (c *serverCommand) updateBack() error {
	r, err := c.running()
	if err != nil {
		return err
	}
	if !r.service {
		return errors.New("--back is for the server a computer runs as a service: elsewhere, start the version before again")
	}
	done, err := sysvc.BeginUpdate()
	if err != nil {
		return err
	}
	defer done()
	was, err := sysvc.KeptBefore()
	if err != nil {
		return err
	}
	signal.Ignore(os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGPIPE)
	fmt.Fprintf(c.out, "The server stops, and starts as %s...\n", was.Version)
	switch err := c.goesBack(r, r.is, was, c.withDatabase); {
	case errors.Is(err, errSaid):
		return fmt.Errorf("the server does not run: its program is that of %s, which does not answer", was.Version)
	case errors.Is(err, server.ErrByHand):
		return fmt.Errorf("its program is that of %s again, and %w", was.Version, err)
	case err != nil:
		if errors.Is(err, server.ErrCannotGoBack) && !c.withDatabase {
			if f, serr := os.Stat(filepath.Join(r.Dir, server.BeforeFile)); serr == nil {
				err = fmt.Errorf("%w. server update --back --with-database puts back what it held on %s, and what was done since is lost", err, f.ModTime().Local().Format(time.DateTime))
			}
		}
		if again := sysvc.StartServer(); again != nil {
			return errors.Join(err, again)
		}
		return fmt.Errorf("%w\nThe server runs %s, as it did", err, r.is)
	}
	fmt.Fprintf(c.out, "The server runs SnmpLens %s again, and answers.\n", was.Version)
	return nil
}

// updateLook is "server update --check": what a file is, or which release is the latest.
func (c *serverCommand) updateLook(ctx context.Context, file string) error {
	if file == "" {
		latest, err := updater.NewService("SnmpLens", "SnmpLens").Published("").Latest(ctx)
		if err != nil {
			return err
		}
		fmt.Fprintf(c.out, "The latest is SnmpLens %s, and this is %s.\n", latest.Version, updater.Version)
		return nil
	}
	b, end, err := c.release(ctx, runningServer{}, file)
	if err != nil {
		return err
	}
	defer end()
	files, err := b.Whole(ctx)
	if err != nil {
		return err
	}
	for _, f := range files {
		fmt.Fprintf(c.out, "  %-46s %s\n", f.Name, size(f.Size))
	}
	fmt.Fprintf(c.out, "It is whole, and each of its files is the one that was signed. This is %s.\n", updater.Version)
	return nil
}
