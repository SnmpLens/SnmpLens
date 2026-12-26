package cli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/demo"
	"SnmpLens/internal/server"
	"SnmpLens/internal/sysvc"
	"SnmpLens/pkg/datadir"
	"SnmpLens/pkg/updater"
)

// serverUsage is said by "SnmpLens server --help" and for what cannot be read.
const serverUsage = `SnmpLens %s, the server: one SnmpLens for several people, each with an account,
reached from their own windows (Settings > Server) over TLS.

Usage:
  SnmpLens server [--listen HOST:PORT] [--demo]
                                     serve until interrupted. HOST:PORT is
                                     where windows connect, :%d unless told;
                                     --demo fills an empty server with
                                     simulated devices, to try it with none.
                                     The first start makes the account admin.
  SnmpLens server install [--listen HOST:PORT]
                                     install it as a service that starts with
                                     the computer, or update the one installed
                                     (Linux with systemd, as root)
  SnmpLens server uninstall [--purge]
                                     remove the service; --purge deletes all
                                     that it keeps as well
  SnmpLens server user list          say who has an account
  SnmpLens server user add NAME [--role reader|operator|admin] [--write]
                                     give an account: a reader unless told.
                                     --write lets them change values on the
                                     devices, which no role does by itself
  SnmpLens server user set NAME [--role ROLE] [--write=true|false] [--off=true|false]
                                     change what an account may do, or switch
                                     it off
  SnmpLens server user password NAME
                                     change a password, and sign that person
                                     out everywhere
  SnmpLens server user remove NAME   take an account away
  SnmpLens server fingerprint        say the fingerprint of its certificate,
                                     which each person compares once with what
                                     their window shows

A password, that of the first account included, is made here and said once on
the terminal, or read from the standard input with --password-stdin.

Every command takes --data-dir DIR, where the server keeps everything: %s
unless told. It is never the directory of an account's own SnmpLens. Its
certificate is %s there and its key %s: one from an authority may take
their place, and is read again when it changes.
`

// serverCommand is "SnmpLens server" and all that manages one (internal/server).
type serverCommand struct {
	files app.Options
	in    io.Reader
	// out is what the command says, and errs what went wrong.
	out, errs io.Writer
	// read says that a person reads out as it is written: a password is said to nobody
	// else, and never in a log.
	read bool

	dir, listen, role                              string
	demo, purge, write, off, passwordStdin, helped bool
	given                                          map[string]bool
}

// serverCommands are the commands, each with the flags it takes and how many names.
var serverCommands = map[string]struct {
	flags []string
	names int
	do    func(*serverCommand, string) error
}{
	"":              {[]string{"listen", "demo", "password-stdin"}, 0, (*serverCommand).serve},
	"install":       {[]string{"listen", "password-stdin"}, 0, (*serverCommand).install},
	"uninstall":     {[]string{"purge"}, 0, (*serverCommand).uninstall},
	"fingerprint":   {nil, 0, (*serverCommand).fingerprint},
	"user list":     {nil, 0, (*serverCommand).userList},
	"user add":      {[]string{"role", "write", "password-stdin"}, 1, (*serverCommand).userAdd},
	"user set":      {[]string{"role", "write", "off"}, 1, (*serverCommand).userSet},
	"user password": {[]string{"password-stdin"}, 1, (*serverCommand).userPassword},
	"user remove":   {nil, 1, (*serverCommand).userRemove},
}

// errUsage is a command nobody can read.
var errUsage = errors.New("SnmpLens server --help says what there is")

func (c *serverCommand) run(args []string) int {
	err := c.do(args)
	switch {
	case c.helped:
		c.usage(c.out)
		return 0
	case errors.Is(err, errUsage):
		fmt.Fprintln(c.errs, "SnmpLens:", err)
		return 2
	case err != nil:
		fmt.Fprintln(c.errs, "SnmpLens:", err)
		return 1
	}
	return 0
}

func (c *serverCommand) usage(to io.Writer) {
	fmt.Fprintf(to, serverUsage, updater.Version, app.DefaultServerPort, ownServerDir(), server.CertificateFile, server.KeyFile)
}

func (c *serverCommand) do(args []string) error {
	f := flag.NewFlagSet("server", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.StringVar(&c.dir, "data-dir", "", "")
	f.StringVar(&c.listen, "listen", net.JoinHostPort("", strconv.Itoa(app.DefaultServerPort)), "")
	f.StringVar(&c.role, "role", string(accounts.Reader), "")
	f.BoolVar(&c.demo, "demo", false, "")
	f.BoolVar(&c.purge, "purge", false, "")
	f.BoolVar(&c.write, "write", false, "")
	f.BoolVar(&c.off, "off", false, "")
	f.BoolVar(&c.passwordStdin, "password-stdin", false, "")
	// The flags may be anywhere among the words.
	var words []string
	for {
		if err := f.Parse(args); errors.Is(err, flag.ErrHelp) {
			c.helped = true
			return nil
		} else if err != nil {
			return fmt.Errorf("%w; %w", err, errUsage)
		}
		if f.NArg() == 0 {
			break
		}
		words, args = append(words, f.Arg(0)), f.Args()[1:]
	}
	name := ""
	if len(words) > 0 {
		if name, words = words[0], words[1:]; name == "user" && len(words) > 0 {
			name, words = "user "+words[0], words[1:]
		}
	}
	command, ok := serverCommands[name]
	if !ok {
		return fmt.Errorf("there is no command %q; %w", name, errUsage)
	}
	if len(words) != command.names {
		return fmt.Errorf("%q takes %s; %w", strings.TrimSpace("server "+name), []string{"nothing more", "the name of one account"}[command.names], errUsage)
	}
	c.given = map[string]bool{}
	var wrong error
	f.Visit(func(x *flag.Flag) {
		c.given[x.Name] = true
		managed := name == "install" || name == "uninstall"
		if !slices.Contains(command.flags, x.Name) && (x.Name != "data-dir" || managed) {
			wrong = fmt.Errorf("--%s does not go with %q; %w", x.Name, strings.TrimSpace("server "+name), errUsage)
		}
	})
	if wrong != nil {
		return wrong
	}
	return command.do(c, strings.Join(words, ""))
}

// ownServerDir is where a person's own server keeps everything.
func ownServerDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, datadir.Name+"-server")
}

// place is the directory of the server that is meant, and has the rest of this command
// run as whoever it belongs to: the one named, else that of the service this computer
// runs, else a person's own.
func (c *serverCommand) place() (string, error) {
	dir, err := c.dir, error(nil)
	if dir == "" {
		if dir = sysvc.ServerDir(); dir != "" && !sysvc.IsElevated() {
			return "", fmt.Errorf("the server this computer runs as a service keeps everything in %s, which is its own: run this with sudo, or name another directory with --data-dir", dir)
		}
	}
	if dir == "" {
		if dir = ownServerDir(); dir == "" {
			return "", errors.New("this account has no configuration directory: name one with --data-dir")
		}
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return "", err
	}
	if own, err := datadir.Default(); err == nil && dir == own {
		return "", fmt.Errorf("%s is the directory of this account's own SnmpLens: a server has one of its own", dir)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, datadir.ActAsOwner(dir)
}

// serve is "SnmpLens server".
func (c *serverCommand) serve(string) error {
	dir, err := c.place()
	if err != nil {
		return err
	}
	book := accounts.Open(dir)
	if none, err := book.Empty(); err != nil {
		return err
	} else if none {
		if err := c.firstAccount(book); errors.Is(err, errNobodyReads) {
			return fmt.Errorf("%w: SnmpLens server user add NAME --role admin --data-dir %s gives the first", server.ErrNobody, dir)
		} else if err != nil {
			return err
		}
	}
	files := c.files
	files.Programs = sysvc.ServicePrograms()
	o := server.Options{DataDir: dir, Listen: c.listen, Version: updater.Version, App: files}
	if c.demo {
		o.Started = tryout
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	s, err := server.Start(o)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.out, "SnmpLens %s serves on %s, from %s.\nThe fingerprint of its certificate: %s\n", updater.Version, s.Addr(), dir, s.Fingerprint())
	<-ctx.Done()
	stop() // again, and it ends at once
	s.Stop()
	fmt.Fprintln(c.out, "SnmpLens stopped.")
	return nil
}

// firstAccount makes the one administrator a new server begins with. A password made
// here is said to a person and never in a log, so without either there is none.
func (c *serverCommand) firstAccount(book *accounts.Book) error {
	const name = "admin"
	if !c.read && !c.passwordStdin {
		return errNobodyReads
	}
	password, made, err := c.password()
	if err != nil {
		return err
	}
	if err := book.Add(name, password, accounts.Rights{Role: accounts.Admin}); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "The first account is %s, an administrator's.\n", name)
	c.say(name, password, made)
	return nil
}

// errNobodyReads is a password with nobody to say it to.
var errNobodyReads = errors.New("the first account needs a password, which is said on a terminal alone: run this on one, or give it with --password-stdin")

// tryout fills an empty server with simulated devices, on this computer alone.
func tryout(a *app.App, life *app.Lifecycle) {
	if len(a.ListSimulatedDevices()) > 0 {
		return
	}
	was := life.GeneralSettings()
	g := was
	g.Port, g.TrapPort = 1161, 1162
	bench := demo.Bench{Traps: g.TrapPort, At: func(i int) (string, int) { return fmt.Sprintf("127.0.7.%d", i+1), g.Port }}
	if runtime.GOOS == "darwin" { // which has 127.0.0.1 alone
		bench.At = func(i int) (string, int) { return "127.0.0.1", 11610 + i }
	}
	if err := errors.Join(life.SaveGeneralSettings(was, g), demo.Make(a, life, bench)); err != nil {
		log.Printf("server: the simulated devices are not all there: %v", err)
	}
}

func (c *serverCommand) install(string) error {
	if _, _, err := net.SplitHostPort(c.listen); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return err
	}
	var print string
	err = sysvc.InstallServer(exe, c.listen, func(dir string) error {
		if err := c.firstAccount(accounts.Open(dir)); err != nil {
			return err
		}
		var err error
		print, err = server.Fingerprint(dir)
		return err
	}, func(address string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Answers(ctx, address, sysvc.ServerDir())
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(c.out, "The server runs, on %s, and starts with this computer.\n", c.listen)
	if print != "" {
		fmt.Fprintf(c.out, "The fingerprint of its certificate: %s\n", print)
	}
	return nil
}

func (c *serverCommand) uninstall(string) error {
	if err := sysvc.UninstallServer(c.purge); err != nil {
		return err
	}
	fmt.Fprintln(c.out, "The server is removed.")
	return nil
}

func (c *serverCommand) fingerprint(string) error {
	dir, err := c.place()
	if err != nil {
		return err
	}
	print, err := server.Fingerprint(dir)
	if err == nil {
		fmt.Fprintln(c.out, print)
	}
	return err
}

func (c *serverCommand) book() (*accounts.Book, string, error) {
	dir, err := c.place()
	return accounts.Open(dir), dir, err
}

func (c *serverCommand) userList(string) error {
	book, dir, err := c.book()
	if err != nil {
		return err
	}
	list, err := book.List()
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintln(c.out, "Nobody has an account in", dir)
		return nil
	}
	w := tabwriter.NewWriter(c.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tROLE\tMAY WRITE\tSEES\tLAST IN")
	for _, a := range list {
		sees := "every target"
		if a.Scoped() {
			sees = fmt.Sprintf("%d group(s) of targets", len(a.Groups))
		}
		role, last := string(a.Role), "not signed in"
		if a.Disabled {
			role += " (off)"
		}
		for _, t := range a.Tokens {
			if seen := t.Seen.Local().Format(time.DateTime); last == "not signed in" || seen > last {
				last = seen
			}
		}
		fmt.Fprintf(w, "%s\t%s\t%t\t%s\t%s\n", a.Name, role, a.Writes, sees, last)
	}
	return w.Flush()
}

// password is the one given on the standard input, or one made here, which made says.
func (c *serverCommand) password() (password string, made bool, err error) {
	if !c.passwordStdin {
		return accounts.RandomPassword(), true, nil
	}
	line, err := bufio.NewReader(io.LimitReader(c.in, 4096)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", false, err
	}
	return strings.TrimRight(line, "\r\n"), false, nil
}

func (c *serverCommand) say(name, password string, made bool) {
	if made {
		fmt.Fprintf(c.out, "The password of %s, which is not said again: %s\n", name, password)
	}
}

func (c *serverCommand) userAdd(name string) error {
	password, made, err := c.password()
	if err != nil {
		return err
	}
	book, dir, err := c.book()
	if err != nil {
		return err
	}
	if err := book.Add(name, password, accounts.Rights{Role: accounts.Role(c.role), Writes: c.write}); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "%s has an account, %s, in %s.\n", name, c.role, dir)
	c.say(name, password, made)
	return nil
}

func (c *serverCommand) userSet(name string) error {
	if !c.given["role"] && !c.given["write"] && !c.given["off"] {
		return fmt.Errorf("--role, --write or --off says what to change; %w", errUsage)
	}
	book, _, err := c.book()
	if err != nil {
		return err
	}
	if err := book.ChangeRights(name, func(r accounts.Rights) (accounts.Rights, error) {
		if c.given["role"] {
			r.Role = accounts.Role(c.role)
		}
		if c.given["write"] {
			r.Writes = c.write
		}
		if c.given["off"] {
			r.Disabled = c.off
		}
		return r, nil
	}); err != nil {
		return err
	}
	return c.userList("")
}

func (c *serverCommand) userPassword(name string) error {
	password, made, err := c.password()
	if err != nil {
		return err
	}
	book, _, err := c.book()
	if err != nil {
		return err
	}
	if err := book.SetPassword(name, password); err != nil {
		return err
	}
	if !made {
		fmt.Fprintf(c.out, "The password of %s is changed.\n", name)
	}
	c.say(name, password, made)
	return nil
}

func (c *serverCommand) userRemove(name string) error {
	book, _, err := c.book()
	if err != nil {
		return err
	}
	if err := book.Remove(name); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "%s has no account any more.\n", name)
	return nil
}
