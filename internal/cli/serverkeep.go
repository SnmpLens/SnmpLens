package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"os/user"
	"strconv"
	"syscall"
	"text/tabwriter"
	"time"

	"golang.org/x/term"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/server"
	"SnmpLens/internal/sysvc"
	"SnmpLens/pkg/backup"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/datadir"
)

// The commands on what a server keeps: its database, the key of its identifiers and its
// backups (internal/server: move.go, key.go, backup.go).

// asker reads what a person types, which nobody sees: nil where nobody types.
func asker(in, to *os.File) func(what string) (string, error) {
	if !term.IsTerminal(int(in.Fd())) {
		return nil
	}
	return func(what string) (string, error) {
		fmt.Fprint(to, what, ": ")
		typed, err := term.ReadPassword(int(in.Fd()))
		fmt.Fprintln(to)
		return string(typed), err
	}
}

// interruptible ends when whoever runs this command stops it, which then leaves nothing half
// done behind (stopped). A second time, it stops there and then.
func interruptible() (context.Context, context.CancelFunc) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop)
	return ctx, stop
}

// stopped says so of a command that ended because its person stopped it.
func stopped(err error) error {
	if errors.Is(err, context.Canceled) {
		return errors.New("stopped before the end: it can be begun again")
	}
	return err
}

// progress says how far a copy is, now and then, to whoever watches it.
func (c *serverCommand) progress() func(readings int64) {
	next := time.Now().Add(5 * time.Second)
	return func(readings int64) {
		if c.read && time.Now().After(next) {
			fmt.Fprintf(c.out, "%d readings so far...\n", readings)
			next = time.Now().Add(5 * time.Second)
		}
	}
}

func (c *serverCommand) database(string) error {
	p, err := c.place()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), answersWithin)
	defer cancel()
	d, err := p.Describe(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.out, "The server of %s works from %s\n%s, %s", p.Dir, d.Database, d.What(), size(d.Size))
	if d.Accounts == 0 {
		fmt.Fprintln(c.out, ", which nobody has an account in.")
	} else {
		fmt.Fprintf(c.out, ", %d account(s).\n", d.Accounts)
	}
	if len(d.Applied) == 0 {
		return nil
	}
	fmt.Fprintln(c.out)
	w := tabwriter.NewWriter(c.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "PART\tVERSION\tSINCE\tBY SNMPLENS\tWHAT CHANGED")
	for _, a := range d.Applied {
		fmt.Fprintf(w, "%s\t%d\t%s\t%s\t%s\n", a.Part, a.Version, a.At.Local().Format(time.DateTime), a.App, a.Name)
	}
	return w.Flush()
}

func size(octets int64) string {
	units := []string{"kB", "MB", "GB", "TB"}
	n, i := float64(octets)/1000, 0
	for ; n >= 1000 && i < len(units)-1; i++ {
		n /= 1000
	}
	return fmt.Sprintf("%.3g %s", n, units[i])
}

func (c *serverCommand) databaseUse(address string) error {
	p, err := c.place()
	if err != nil {
		return err
	}
	if address == "" {
		if address = p.Database; address == "" {
			return fmt.Errorf("which database? Its address, or %q for one in the directory; %w", server.InFile, errUsage)
		}
	} else if database.HasPassword(address) {
		return errors.New("everybody on this computer may read what is typed there, and an address with its password is not taken: leave it out, and it is asked for, or give it with --password-stdin")
	} else if address, err = c.withPassword(p, address); err != nil {
		return err
	}
	ctx, stop := interruptible()
	defer stop()
	at, m, err := p.Use(ctx, address, c.apart, c.progress())
	switch {
	case errors.Is(err, server.ErrBoth):
		return fmt.Errorf("%w: empty the one that is not to be kept, or have the server work from the other as it is with --no-copy", err)
	case err != nil:
		return stopped(err)
	}
	if m.Rows > 0 {
		fmt.Fprintf(c.out, "What the server kept is copied: %d rows and %d readings.\n", m.Rows, m.Readings)
	}
	fmt.Fprintf(c.out, "It works from %s once it is started.\n", at)
	if given := p.AddressGiven(); given != "" && address != p.Database {
		fmt.Fprintf(c.out, "But it is given an address, in %s, which comes first: change it there.\n", given)
	}
	return nil
}

// withPassword is the address of a database with the password to it, given or asked for:
// some want none.
func (c *serverCommand) withPassword(p server.Place, address string) (string, error) {
	password := ""
	switch {
	case !database.IsServer(address):
		return address, nil
	case c.passwordStdin:
		given, _, err := c.password()
		if err != nil {
			return "", err
		}
		password = given
	case p.Password != "":
		return address, nil // it is added wherever the address is read
	case c.ask != nil:
		at, err := database.Where(address)
		if err != nil {
			return "", err
		}
		if password, err = c.ask("The password of " + at + ", or nothing when it asks for none"); err != nil {
			return "", err
		}
	}
	if password == "" {
		return address, nil
	}
	return database.WithPassword(address, password)
}

func (c *serverCommand) keyChange(string) error {
	p, err := c.place()
	if err != nil {
		return err
	}
	ctx, stop := interruptible()
	defer stop()
	is, was, err := p.ChangeKey(ctx)
	var given *server.GivenKey
	switch {
	case errors.As(err, &given) && given.Credential:
		return fmt.Errorf("%w: SnmpLens server key seal gives it another", err)
	case errors.As(err, &given):
		return fmt.Errorf("%w: put the one that is there in %s.old and another in its place, as openssl rand -base64 32 writes one, and start the server, which then changes from one to the other", err, given.In)
	case err != nil:
		return err
	}
	fmt.Fprintf(c.out, "The identifiers are sealed with a new key, in %s.\nThe one before is in %s: it opens copies made of the database until now, and nothing else. Delete it when there are none to keep.\n", is, was)
	return nil
}

// withoutKey has a server whose key is lost go on without it, as do does, which says for how
// many identifiers, and ends with done. When systemd has that key and this computer does not
// open it any more, do is tried first, and systemd is asked for it no longer: the server
// would not start.
func (c *serverCommand) withoutKey(p server.Place, do func(ctx context.Context, try bool) (n int, err error), done string) error {
	ctx, stop := interruptible()
	defer stop()
	var shut []string
	for _, name := range []string{server.KeyCredential, server.KeyBeforeCredential} {
		if p.Shut[name] != nil {
			shut = append(shut, name)
			delete(p.Shut, name)
		}
	}
	if len(shut) > 0 {
		var found *server.NotLost
		err := datadir.AsOwner(p.Dir, func() error { _, err := do(ctx, true); return err })
		if err != nil && !errors.As(err, &found) {
			return err
		}
		if err := sysvc.SetAside(shut, server.Credentials); err != nil {
			return err
		}
		if found != nil {
			fmt.Fprintf(c.out, "The key in %s opens its identifiers: the server goes on with it, and not with the one that systemd was to open.\n", found.In)
			return nil
		}
	}
	if err := asOwner(p.Dir); err != nil {
		return err
	}
	n, err := do(ctx, false)
	if err != nil {
		return err
	}
	if n == 0 {
		fmt.Fprintln(c.out, "It keeps no identifiers, and needs no key of before.")
	} else {
		fmt.Fprintf(c.out, "%d identifier(s) %s.\n", n, done)
	}
	if len(shut) > 0 {
		fmt.Fprintln(c.out, "Its key is a file of its directory from now on: SnmpLens server key seal seals one again.")
	}
	return nil
}

func (c *serverCommand) keyForget(string) error {
	p, err := c.where()
	if err != nil {
		return err
	}
	return c.withoutKey(p, p.Forget, "that nothing opens any more are forgotten: they are to be typed again")
}

func (c *serverCommand) keyRestore(file string) error {
	p, err := c.where()
	if err != nil {
		return err
	}
	from, err := c.opened(file)
	if err != nil {
		return err
	}
	defer from.Close()
	passphrase, err := c.passphraseOf()
	if err != nil {
		return err
	}
	key, head, err := server.KeyOf(from, passphrase)
	if err != nil {
		return err
	}
	return c.withoutKey(p, func(ctx context.Context, try bool) (int, error) { return p.TakeKey(ctx, key, try) },
		"open again, with the key of the backup made on "+madeOn(head))
}

func (c *serverCommand) keySeal(string) error {
	if sysvc.IsElevated() {
		if _, shut := credentials(); unopened(shut) != nil {
			return unopened(shut) // systemd would not start the server again
		}
	}
	tpm, err := sysvc.SealServerKey(sysvc.Sealing{Key: server.NewKeyFile(), Name: server.KeyCredential, Before: server.KeyBeforeCredential,
		Names: server.Credentials, Variable: envKey, Left: []string{server.SecretsKeyFile, server.SecretsKeyFile + ".old"}, Answers: serviceAnswers})
	if err != nil {
		return err
	}
	with := "this computer's TPM"
	if !tpm {
		with = "a key of this computer's disk: systemd finds no TPM that it can use (systemd-creds has-tpm2 says what is missing)"
	}
	fmt.Fprintf(c.out, "The identifiers are sealed with a new key, which is itself sealed with %s.\nNo other computer opens it: keep a backup, which holds it under a passphrase (SnmpLens server backup).\n", with)
	return nil
}

// passphrase is the one a backup is sealed with: given, else made or asked for, which only a
// person can be told or ask.
func (c *serverCommand) passphrase(other func() (string, error)) (string, error) {
	if c.passwordStdin {
		given, _, err := c.password()
		return given, err
	}
	if file := os.Getenv(envPassphrase); file != "" {
		return secretIn(file)
	}
	return other()
}

var errPassphrase = errors.New("a backup is sealed with a passphrase: give it with --password-stdin, or in the file that " + envPassphrase + " names")

func (c *serverCommand) backup(file string) (failed error) {
	p, err := c.where()
	if err != nil {
		return err
	}
	made := ""
	passphrase, err := c.passphrase(func() (string, error) {
		if !c.read || file == "-" {
			return "", errPassphrase
		}
		made = accounts.RandomPassword()
		return made, nil
	})
	if err != nil {
		return err
	}
	to, said := c.out, c.errs
	if file == "-" {
		if c.read {
			return errors.New("a backup is not to be read on a terminal: name a file")
		}
	} else {
		// As whoever runs this, and what follows as the server's own account. One that is
		// there is never written over.
		f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		defer func() {
			if failed = errors.Join(failed, f.Sync(), f.Close()); failed != nil {
				// Whole or not at all, but for an empty file where that account may not delete.
				_ = os.Truncate(file, 0)
				_ = os.Remove(file)
			}
		}()
		to, said = f, c.out
	}
	if err := asOwner(p.Dir); err != nil {
		return err
	}
	ctx, stop := interruptible()
	defer stop()
	if _, err := p.Backup(ctx, to, file, passphrase, !c.light); err != nil {
		return stopped(err)
	}
	fmt.Fprintf(said, "The server of %s is backed up in %s: what it keeps, the key of its identifiers and its certificate.\n", p.Dir, file)
	if c.light {
		fmt.Fprintln(said, "What the monitoring sessions read is not in it.")
	}
	if made != "" {
		fmt.Fprintf(said, "Nothing opens it without its passphrase, which is not said again: %s\n", made)
	}
	return nil
}

func (c *serverCommand) restore(file string) error {
	p, err := c.where()
	if err != nil {
		return err
	}
	from, err := c.opened(file)
	if err != nil {
		return err
	}
	defer from.Close()
	if err := asOwner(p.Dir); err != nil {
		return err
	}
	read := bufio.NewReader(from)
	if head, _ := read.Peek(16); server.IsCopy(head) {
		ctx, stop := interruptible()
		defer stop()
		if _, err := p.RestoreCopy(ctx, read, c.progress()); err != nil {
			return stopped(err)
		}
		fmt.Fprintf(c.out, "The server is as it was before its tables changed, in %s.\n", p.Dir)
		return nil
	}
	return c.restored(p, read)
}

// opened is the backup in a file, or on the standard input.
func (c *serverCommand) opened(file string) (io.ReadCloser, error) {
	if file != "-" {
		return os.Open(file)
	}
	if c.passwordStdin {
		return nil, errors.New("the standard input holds the backup or its passphrase, and not both")
	}
	return io.NopCloser(c.in), nil
}

// madeOn is when a backup was made, as this computer tells the time.
func madeOn(h backup.StreamHead) string {
	at, err := time.Parse(time.RFC3339, h.CreatedAt)
	if err != nil {
		return h.CreatedAt
	}
	return at.Local().Format(time.DateTime)
}

// passphraseOf is the one a backup there is was sealed with.
func (c *serverCommand) passphraseOf() (string, error) {
	return c.passphrase(func() (string, error) {
		if c.ask == nil {
			return "", errPassphrase
		}
		return c.ask("The passphrase of the backup")
	})
}

func (c *serverCommand) restored(p server.Place, from io.Reader) error {
	passphrase, err := c.passphraseOf()
	if err != nil {
		return err
	}
	ctx, stop := interruptible()
	defer stop()
	r, err := p.Restore(ctx, from, passphrase, c.progress())
	if err != nil {
		return stopped(err)
	}
	fmt.Fprintf(c.out, "The server is as it was on %s, in %s.\n", madeOn(r.StreamHead), p.Dir)
	if !r.Certificate {
		fmt.Fprintln(c.out, "It has a certificate of its own, and not the one it showed: each window asks for its fingerprint again.")
	}
	return nil
}

// first fills the directory of a server that is installed: from a backup, or with the first
// account.
func (c *serverCommand) first(p server.Place) error {
	if c.from == "" {
		return c.somebody(p)
	}
	from, err := c.opened(c.from)
	if err != nil {
		return err
	}
	defer from.Close()
	return c.restored(p, from)
}

// whoRuns is the account of this computer a command is run from.
func whoRuns() string {
	if by := os.Getenv("SUDO_USER"); by != "" {
		return by
	}
	u, err := user.Current()
	if err != nil {
		return strconv.Itoa(os.Getuid()) // a container may name nobody
	}
	return u.Username
}
