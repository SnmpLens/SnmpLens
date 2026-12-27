package cli

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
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
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/datadir"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/syslog"
	"SnmpLens/pkg/updater"
)

// serverUsage is said by "SnmpLens server --help" and for what cannot be read.
const serverUsage = `SnmpLens %s, the server: one SnmpLens for several people, each with an account,
reached from their own windows (Settings > Server) over TLS.

Usage:
  SnmpLens server [--listen HOST:PORT] [--demo] [--log-level LEVEL]
                  [--log-format text|json] [--syslog tls://HOST:PORT]
                                     serve until interrupted. HOST:PORT is
                                     where windows connect, :%d unless told;
                                     --demo fills an empty server with
                                     simulated devices, to try it with none.
                                     The first start makes the account admin.
  SnmpLens server install [--listen HOST:PORT] [--restore FILE]
                                     install it as a service that starts with
                                     the computer, or update the one installed
                                     (Linux with systemd, as root). --restore
                                     has a new one begin with a backup
  SnmpLens server uninstall [--purge]
                                     remove the service; --purge deletes all
                                     that it keeps as well
  SnmpLens server check              say whether it answers, and until when its
                                     certificate is good
  SnmpLens server update [FILE] [--check]
                                     update it with the file of a release that
                                     has everything in it, %s,
                                     - for the standard input: the packages it
                                     gives its windows, then its own program,
                                     which is put back if it does not answer (as
                                     root, for the one installed). Without FILE
                                     the latest is downloaded. --check changes
                                     nothing, and says what the file is
  SnmpLens server update --back [--with-database]
                                     go back to the version before the last
                                     update. When that one cannot use the
                                     database any more, --with-database puts
                                     back what it held then: what was done since
                                     is lost
  SnmpLens server user list          say who has an account
  SnmpLens server user add NAME [--role reader|operator|admin] [--write] [--mibs]
                                     [--agent]
                                     give an account: a reader unless told.
                                     --write lets them change values on the
                                     devices, and --agent has an AI agent on
                                     their computer read what they see: no role
                                     does either by itself. --mibs lets them
                                     change the MIBs everybody has, which an
                                     administrator does
  SnmpLens server user set NAME [--role ROLE] [--write=true|false]
                                     [--mibs=true|false] [--agent=true|false]
                                     [--off=true|false]
                                     change what an account may do, or switch
                                     it off
  SnmpLens server user password NAME
                                     change a password, and sign that person
                                     out everywhere
  SnmpLens server user unlock NAME   open an account that too many wrong tries
                                     locked
  SnmpLens server user invite NAME   make the code that lets one more computer of
                                     theirs in, where only those that were let
                                     in come in: good once, for a week
  SnmpLens server user factors NAME [--remove]
                                     say what else than a password proves who
                                     they are, or take it away from somebody who
                                     lost it, and sign them out everywhere
  SnmpLens server user remove NAME   take an account away
  SnmpLens server directory          say which directory of a company says who
                                     people are, and what its groups give. It is
                                     set in the window of an administrator, in
                                     Settings > Server > Directory
  SnmpLens server directory check [NAME]
                                     ask it, and who NAME is there
  SnmpLens server directory off      have nobody come in by it, and sign out
                                     whoever did
  SnmpLens server provider           say where people sign in by their browser
                                     (OpenID Connect), and what that gives. It
                                     is set in the window of an administrator, in
                                     Settings > Server > Browser sign-in
  SnmpLens server provider check     ask it what it is, and whether it knows this
                                     server
  SnmpLens server provider off       have nobody sign in by it, and sign out
                                     whoever did
  SnmpLens server mib list           say which MIBs everybody has
  SnmpLens server mib add PATH...    give them MIBs: files, folders with all
                                     that is under them, ZIP archives. The
                                     windows that are open have them at once
  SnmpLens server mib remove NAME    take one away, by its file or its module
  SnmpLens server fingerprint        say the fingerprint of its certificate,
                                     which each person compares once with what
                                     their window shows

What it keeps. The server is stopped for these, but for database and backup:
  SnmpLens server backup FILE [--without-readings]
                                     write all of it in one file, sealed under
                                     a passphrase; - is the standard output.
                                     --without-readings leaves out what the
                                     monitoring sessions read
  SnmpLens server restore FILE       have a directory that holds no server hold
                                     the one of a backup, whichever database
                                     each works from
  SnmpLens server database           say which database it works from, and what
                                     its tables went through
  SnmpLens server database use postgres://USER@HOST:PORT/NAME|file [--no-copy]
                                     work from a PostgreSQL database, or from a
                                     file of the directory again: what it keeps
                                     is copied there, unless --no-copy
  SnmpLens server key change         seal the identifiers with a new key
  SnmpLens server key seal           have systemd keep that key, sealed with
                                     this computer's TPM when it has one (as
                                     root, for the one installed)
  SnmpLens server key restore FILE   when that key is lost, as one a TPM sealed is
                                     once the TPM is replaced or reset: have the
                                     one of a backup back, and nothing else of it
  SnmpLens server key forget         when no backup has it: forget the
                                     identifiers, which are to be typed again

A password or a passphrase, that of the first account included, is made here
and said once on the terminal, or read from the standard input with
--password-stdin. One that exists already is asked for.

Every command takes --data-dir DIR, where the server keeps everything: %s
unless told. It is never the directory of an account's own SnmpLens. Its
certificate is %s there and its key %s: one from an authority may take
their place, and is read again when it changes.

A container says the same in its environment, a flag coming first:
  %-33s  --data-dir
  %-33s  --listen
  %-33s  the address of its database
  %-33s  a file with the password to it
  %-33s  a file with the key of the identifiers, as
                                     openssl rand -base64 32 writes one; another
                                     takes its place when the one before is
                                     beside it, with .old after its name
  %-33s  its certificate, and those between it and
                                     its authority
  %-33s  the key of that certificate
  %-33s  a file with the password of the first
                                     account
  %-33s  a file with the passphrase of its backups

Its log is written on the standard error, which systemd and a container keep:
what it does, who comes and goes, what each does and what is refused.
  %-33s  --log-level: debug, info, warn or error, info
                                     unless told
  %-33s  --log-format: text, or json for a program
  %-33s  --syslog: a collector it is sent to as well,
                                     with the record of who did what, as
                                     tls://logs.example.com:6514 (or tcp://, or
                                     udp://, which say it in clear)
  %-33s  the authority of that collector's certificate
  %-33s  the certificate shown to it
  %-33s
                                     the key of that certificate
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
	// ask asks whoever types for a secret, which nobody sees: nil when nobody does.
	ask func(what string) (string, error)

	dir, listen, role, from, level, format, syslog                                    string
	demo, purge, remove, write, mibs, agent, off, passwordStdin, apart, light, helped bool
	// back, look and withDatabase are what server update does otherwise.
	back, look, withDatabase bool
	given                    map[string]bool
	// words are what the command is told about.
	words []string
}

// serverCommands are the commands: the flags each takes, and what it is told about, "" for
// nothing.
var serverCommands = map[string]struct {
	flags []string
	about string
	do    func(*serverCommand, string) error
}{
	"":                {[]string{"listen", "demo", "password-stdin", "log-level", "log-format", "syslog"}, "", (*serverCommand).serve},
	"install":         {[]string{"listen", "restore", "password-stdin"}, "", (*serverCommand).install},
	"uninstall":       {[]string{"purge"}, "", (*serverCommand).uninstall},
	"check":           {nil, "", (*serverCommand).check},
	"update":          {[]string{"check", "back", "with-database"}, aRelease, (*serverCommand).update},
	"fingerprint":     {nil, "", (*serverCommand).fingerprint},
	"user list":       {nil, "", withPeople((*serverCommand).userList)},
	"user add":        {[]string{"role", "write", "mibs", "agent", "password-stdin"}, anAccount, withPeople((*serverCommand).userAdd)},
	"user set":        {[]string{"role", "write", "mibs", "agent", "off"}, anAccount, (*serverCommand).userSet},
	"user password":   {[]string{"password-stdin"}, anAccount, withPeople((*serverCommand).userPassword)},
	"user unlock":     {nil, anAccount, withPeople((*serverCommand).userUnlock)},
	"user invite":     {nil, anAccount, withPeople((*serverCommand).userInvite)},
	"user factors":    {[]string{"remove"}, anAccount, withPeople((*serverCommand).userFactors)},
	"user remove":     {nil, anAccount, withPeople((*serverCommand).userRemove)},
	"directory":       {nil, "", withPeople((*serverCommand).directory)},
	"directory check": {nil, anAccount, withPeople((*serverCommand).directoryCheck)},
	"directory off":   {nil, "", withPeople((*serverCommand).directoryOff)},
	"provider":        {nil, "", withPeople((*serverCommand).provider)},
	"provider check":  {nil, "", withPeople((*serverCommand).providerCheck)},
	"provider off":    {nil, "", withPeople((*serverCommand).providerOff)},
	"mib list":        {nil, "", withPeople((*serverCommand).mibList)},
	"mib add":         {nil, someFiles, (*serverCommand).mibAdd},
	"mib remove":      {nil, aMib, withPeople((*serverCommand).mibRemove)},
	"database":        {nil, "", (*serverCommand).database},
	"database use":    {[]string{"no-copy", "password-stdin"}, aDatabase, (*serverCommand).databaseUse},
	"key change":      {nil, "", (*serverCommand).keyChange},
	"key seal":        {nil, "", (*serverCommand).keySeal},
	"key restore":     {[]string{"password-stdin"}, aFile, (*serverCommand).keyRestore},
	"key forget":      {nil, "", (*serverCommand).keyForget},
	"backup":          {[]string{"without-readings", "password-stdin"}, aFile, (*serverCommand).backup},
	"restore":         {[]string{"password-stdin"}, aFile, (*serverCommand).restore},
}

// What a command is told about.
const (
	anAccount = "the name of one account"
	aDatabase = "the address of one database"
	aFile     = "the name of one file"
	someFiles = "the names of files, folders or ZIP archives"
	aMib      = "the name of one MIB"
	aRelease  = "the file of one release"
)

// byRoot are the commands on the service itself, whose directory is known.
var byRoot = []string{"install", "uninstall", "key seal"}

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
	case errors.Is(err, errSaid):
		return 1
	case err != nil:
		fmt.Fprintln(c.errs, "SnmpLens:", err)
		return 1
	}
	return 0
}

func (c *serverCommand) usage(to io.Writer) {
	fmt.Fprintf(to, serverUsage, updater.Version, app.DefaultServerPort, updater.BundleFile, ownServerDir(), server.CertificateFile, server.KeyFile,
		envDir, envListen, envDatabase, envDatabasePassword, envKey, envCertificate, envCertificateKey, envPassword, envPassphrase,
		envLogLevel, envLogFormat, envSyslog, envSyslogCA, envSyslogCertificate, envSyslogKey)
}

func (c *serverCommand) do(args []string) error {
	f := flag.NewFlagSet("server", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.StringVar(&c.dir, "data-dir", "", "")
	f.StringVar(&c.listen, "listen", os.Getenv(envListen), "")
	f.StringVar(&c.level, "log-level", os.Getenv(envLogLevel), "")
	f.StringVar(&c.format, "log-format", os.Getenv(envLogFormat), "")
	f.StringVar(&c.syslog, "syslog", os.Getenv(envSyslog), "")
	f.StringVar(&c.role, "role", string(accounts.Reader), "")
	f.BoolVar(&c.demo, "demo", false, "")
	f.BoolVar(&c.purge, "purge", false, "")
	f.BoolVar(&c.remove, "remove", false, "")
	f.BoolVar(&c.write, "write", false, "")
	f.BoolVar(&c.mibs, "mibs", false, "")
	f.BoolVar(&c.agent, "agent", false, "")
	f.BoolVar(&c.off, "off", false, "")
	f.BoolVar(&c.passwordStdin, "password-stdin", false, "")
	f.BoolVar(&c.apart, "no-copy", false, "")
	f.BoolVar(&c.light, "without-readings", false, "")
	f.BoolVar(&c.back, "back", false, "")
	f.BoolVar(&c.look, "check", false, "")
	f.BoolVar(&c.withDatabase, "with-database", false, "")
	f.StringVar(&c.from, "restore", "", "")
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
	// Its name is of two words, or of one.
	name := strings.Join(words[:min(2, len(words))], " ")
	command, ok := serverCommands[name]
	if !ok {
		name = words[0]
		command, ok = serverCommands[name]
	}
	if !ok {
		return fmt.Errorf("there is no command %q; %w", strings.Join(words, " "), errUsage)
	}
	c.words = words[len(strings.Fields(name)):]
	least, most := 0, 0
	if command.about != "" {
		least, most = 1, 1
	}
	switch name {
	case "database use", "directory check", "update":
		least = 0
	case "mib add":
		most = len(c.words)
	}
	if len(c.words) < least || len(c.words) > most {
		return fmt.Errorf("%q takes %s; %w", strings.TrimSpace("server "+name), cmp.Or(command.about, "nothing more"), errUsage)
	}
	c.given = map[string]bool{}
	var wrong error
	f.Visit(func(x *flag.Flag) {
		c.given[x.Name] = true
		if !slices.Contains(command.flags, x.Name) && (x.Name != "data-dir" || slices.Contains(byRoot, name)) {
			wrong = fmt.Errorf("--%s does not go with %q; %w", x.Name, strings.TrimSpace("server "+name), errUsage)
		}
	})
	if wrong != nil {
		return wrong
	}
	for _, v := range misnamed(os.Environ()) {
		fmt.Fprintf(c.errs, "SnmpLens: %s is in the environment and means nothing to a server; SnmpLens server --help lists what does\n", v)
	}
	if name != "" {
		log.SetOutput(io.Discard) // a command says what it does, and what goes wrong
	}
	return command.do(c, strings.Join(c.words, " "))
}

// ownServerDir is where a person's own server keeps everything.
func ownServerDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, datadir.Name+"-server")
}

// What a server may be told by its environment, as one in a container is. A flag that says
// the same comes first.
const (
	envDir              = "SNMPLENS_DATA_DIR"
	envListen           = "SNMPLENS_LISTEN"
	envDatabase         = "SNMPLENS_DATABASE"
	envDatabasePassword = "SNMPLENS_DATABASE_PASSWORD_FILE"
	envKey              = "SNMPLENS_KEY_FILE"
	envCertificate      = "SNMPLENS_CERTIFICATE_FILE"
	envCertificateKey   = "SNMPLENS_CERTIFICATE_KEY_FILE"
	envPassword         = "SNMPLENS_ADMIN_PASSWORD_FILE"
	envPassphrase       = "SNMPLENS_BACKUP_PASSPHRASE_FILE"

	envLogLevel          = "SNMPLENS_LOG_LEVEL"
	envLogFormat         = "SNMPLENS_LOG_FORMAT"
	envSyslog            = "SNMPLENS_SYSLOG"
	envSyslogCA          = "SNMPLENS_SYSLOG_CA_FILE"
	envSyslogCertificate = "SNMPLENS_SYSLOG_CERTIFICATE_FILE"
	envSyslogKey         = "SNMPLENS_SYSLOG_CERTIFICATE_KEY_FILE"
)

// listenHere is where a server listens that is told nothing.
var listenHere = net.JoinHostPort("", strconv.Itoa(app.DefaultServerPort))

// variables are all of them.
var variables = []string{envDir, envListen, envDatabase, envDatabasePassword, envKey, envCertificate, envCertificateKey, envPassword, envPassphrase,
	envLogLevel, envLogFormat, envSyslog, envSyslogCA, envSyslogCertificate, envSyslogKey}

// linked are the variables Kubernetes gives every container about its services, one of
// which may be called snmplens, and those of this repository's tests.
var linked = regexp.MustCompile(`^SNMPLENS_(TEST_|(.*_)?(SERVICE|PORT)(_|$))`)

// misnamed are the variables of an environment that look like a server's and are none: one
// typed wrong is a server that begins again beside the one there is.
func misnamed(environment []string) (names []string) {
	for _, v := range environment {
		name, _, _ := strings.Cut(v, "=")
		if strings.HasPrefix(name, "SNMPLENS_") && !slices.Contains(variables, name) && !linked.MatchString(name) {
			names = append(names, name)
		}
	}
	return names
}

// place is where the server that is meant keeps everything, and has the rest of this
// command run as whoever that belongs to.
func (c *serverCommand) place() (server.Place, error) {
	p, err := c.where()
	if err != nil {
		return p, err
	}
	return p, asOwner(p.Dir)
}

// asOwner has the rest of this command run as whoever a server's directory belongs to, and
// makes one that is not there.
func asOwner(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := datadir.ActAsOwner(dir); err != nil {
		return err
	}
	return datadir.Writable(dir)
}

// where is that place: the directory named, else that of the service this computer runs,
// else a person's own.
func (c *serverCommand) where() (p server.Place, err error) {
	dir, service := cmp.Or(c.dir, os.Getenv(envDir)), sysvc.ServerDir()
	if dir == "" {
		if dir = service; dir != "" && !sysvc.IsElevated() {
			return p, fmt.Errorf("the server this computer runs as a service keeps everything in %s, which is its own: run this with sudo, or name another directory with --data-dir", dir)
		}
	}
	if dir == "" {
		if dir = ownServerDir(); dir == "" {
			return p, errors.New("this account has no configuration directory: name one with --data-dir")
		}
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return p, err
	}
	if own, err := datadir.Default(); err == nil && dir == own {
		return p, fmt.Errorf("%s is the directory of this account's own SnmpLens: a server has one of its own", dir)
	}
	p = server.Place{Dir: dir, Database: os.Getenv(envDatabase), Key: os.Getenv(envKey),
		Certificate: os.Getenv(envCertificate), CertificateKey: os.Getenv(envCertificateKey),
		Version: updater.Version, By: whoRuns()}
	if file := os.Getenv(envDatabasePassword); file != "" {
		if p.Password, err = secretIn(file); err != nil {
			return p, err
		}
	}
	if dir == service && sysvc.IsElevated() {
		p.Given, p.Shut = credentials()
	}
	return p, nil
}

// credentials are those of the service this computer runs, with what to do about those it
// does not open.
func credentials() (given map[string][]byte, shut map[string]error) {
	given, shut = sysvc.ServerCredentials(server.Credentials)
	for name, why := range shut {
		do := "SnmpLens server key restore has the one of a backup back, and key forget gives up the identifiers, which are then typed again"
		if name == server.AddressCredential {
			do = "seal the address again, or delete that file, and run SnmpLens server install"
		}
		shut[name] = fmt.Errorf("%w. If its TPM was replaced or reset, it never will: %s", why, do)
	}
	return given, shut
}

// unopened is the first of those credentials, nil for none.
func unopened(shut map[string]error) error {
	for _, name := range server.Credentials {
		if shut[name] != nil {
			return shut[name]
		}
	}
	return nil
}

// secretIn is what a file holds, on one line.
func secretIn(file string) (string, error) {
	raw, err := os.ReadFile(file)
	return strings.TrimRight(string(raw), "\r\n"), err
}

// answersWithin is how long a command waits for the database.
const answersWithin = 20 * time.Second

// people are the accounts of a server, until its database is closed.
type people struct {
	*accounts.Book
	db *database.DB
	at server.Place
}

// wrote puts in the record what a command did to an account.
func (b people) wrote(what, about string) error { return b.at.Wrote(b.db, what, about) }

func peopleOf(p server.Place) (people, error) {
	ctx, cancel := context.WithTimeout(context.Background(), answersWithin)
	defer cancel()
	db, err := p.Open(ctx)
	if err != nil {
		return people{}, err
	}
	book, err := accounts.Open(db)
	if err != nil {
		db.Close()
	}
	return people{book, db, p}, err
}

// serve is "SnmpLens server".
func (c *serverCommand) serve(string) error {
	p, err := c.place()
	if err != nil {
		return err
	}
	log, to, err := c.logs()
	if err != nil {
		return err
	}
	slog.SetDefault(slog.New(log))
	var forward *server.Forwarder
	if to != nil {
		forward = server.Forward(*to, log)
		defer forward.Close()
	}
	if err := c.runs(p, log, forward); err != nil {
		// In the log as well as said: what reads one does not always read the other.
		logs.Errorf("server: %v", err)
		return errSaid
	}
	return nil
}

// errSaid is an error that is in the log already.
var errSaid = errors.New("the server does not run")

// keptLines is how many lines of its log a server shows its administrators.
const keptLines = 5000

// logs is where the server says what it does, and the collector it sends that to, nil for
// none.
func (c *serverCommand) logs() (*logs.Log, *syslog.Collector, error) {
	level, err := logs.LevelOf(c.level)
	if err != nil {
		return nil, nil, err
	}
	format := logs.Text
	switch strings.ToLower(c.format) {
	case "", "text":
		if f, ok := c.errs.(*os.File); ok && logs.IsJournald(f) {
			format = logs.Journald
		}
	case "json":
		format = logs.JSON
	default:
		return nil, nil, fmt.Errorf("%q is no format of a log: text and json are", c.format)
	}
	log := logs.New(logs.Options{Out: c.errs, Level: level, Format: format, Keep: keptLines})
	if c.syslog == "" {
		return log, nil, nil
	}
	to, err := syslog.Parse(c.syslog)
	if err != nil {
		return nil, nil, err
	}
	for _, f := range []struct {
		name string
		to   *string
	}{{envSyslogCA, &to.Authorities}, {envSyslogCertificate, &to.Certificate}, {envSyslogKey, &to.Key}} {
		if file := os.Getenv(f.name); file != "" {
			if to.Protocol != syslog.TLS {
				return nil, nil, fmt.Errorf("%s is of no use to %s: only tls:// shows a certificate", f.name, to)
			}
			raw, err := os.ReadFile(file)
			if err != nil {
				return nil, nil, err
			}
			*f.to = string(raw)
		}
	}
	if to.Protocol == syslog.TLS {
		if _, err := to.TLS(); err != nil {
			return nil, nil, err
		}
	}
	return log, &to, nil
}

func (c *serverCommand) runs(p server.Place, log *logs.Log, forward *server.Forwarder) error {
	if err := c.somebody(p); err != nil {
		return err
	}
	files := c.files
	files.Programs = sysvc.ServicePrograms()
	p.By = "" // what it does from now on, nobody typed
	o := server.Options{Place: p, Listen: cmp.Or(c.listen, listenHere), App: files, Log: log, Forward: forward}
	if c.demo {
		o.Started = tryout
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	s, err := server.Start(o)
	if err != nil {
		return err
	}
	if c.read {
		fmt.Fprintf(c.out, "\nSnmpLens %s serves on %s, from %s.\nThe fingerprint of its certificate: %s\nCtrl+C stops it.\n\n", updater.Version, s.Addr(), p.Dir, s.Fingerprint())
	}
	select {
	case <-ctx.Done():
		s.Stopping("as it was asked to")
	case <-s.Lost():
		err = database.ErrHeld
		s.Stopping("since another works from its database")
	}
	stop() // again, and it ends at once
	s.Stop()
	return err
}

// somebody sees to it that a server has an account at least.
func (c *serverCommand) somebody(p server.Place) error {
	book, err := peopleOf(p)
	if err != nil {
		return err
	}
	defer book.db.Close()
	if none, err := book.Empty(); err != nil || !none {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), answersWithin)
	defer cancel()
	if behind, err := p.Behind(ctx); err != nil {
		return err
	} else if behind != "" {
		return fmt.Errorf("%s holds nobody, and the server of %s works from %s: copy that one over with SnmpLens server database use, or name another directory", book.db, p.Dir, behind)
	}
	if err = c.firstAccount(book); errors.Is(err, errNobodyReads) {
		return fmt.Errorf("%w: SnmpLens server user add NAME --role admin --data-dir %s gives the first, as does a password in the file %s names", server.ErrNobody, p.Dir, envPassword)
	}
	return err
}

// firstAccount makes the one administrator a new server begins with. A password made
// here is said to a person and never in a log, so without either there is none.
func (c *serverCommand) firstAccount(book people) error {
	const name = "admin"
	file := os.Getenv(envPassword)
	if !c.read && !c.passwordStdin && file == "" {
		return errNobodyReads
	}
	var password string
	var made bool
	var err error
	if file != "" && !c.passwordStdin {
		password, err = secretIn(file)
	} else {
		password, made, err = c.password()
	}
	if err != nil {
		return err
	}
	if err := book.add(name, password, accounts.Rights{Role: accounts.Admin}, made); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "The first account is %s, an administrator's.\n", name)
	c.say(name, password, made, true)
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
		logs.Warnf("server: the simulated devices are not all there: %v", err)
	}
}

func (c *serverCommand) install(string) error {
	// Installed again, for another version of it, it listens where the windows look for it.
	c.listen = cmp.Or(c.listen, sysvc.ServerListens(), listenHere)
	if _, _, err := net.SplitHostPort(c.listen); err != nil {
		return err
	}
	if c.from != "" && sysvc.ServerDir() != "" {
		return fmt.Errorf("a server is installed already, in %s: a backup of one comes back where there is none", sysvc.ServerDir())
	}
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return err
	}
	var given map[string][]byte
	if sysvc.IsElevated() {
		var shut map[string]error
		given, shut = credentials()
		if err := unopened(shut); err != nil {
			return err // systemd would not start it
		}
	}
	var print string
	// The unit says where everything is, and not the environment of whoever installs it.
	err = sysvc.InstallServer(exe, c.listen, server.Credentials, func(dir string) (err error) {
		p := server.Place{Dir: dir, Given: given, Version: updater.Version, By: whoRuns()}
		if err := c.first(p); err != nil {
			return err
		}
		print, err = p.Fingerprint()
		return err
	}, c.patiently(serviceAnswers))
	if err != nil {
		return err
	}
	fmt.Fprintf(c.out, "The server runs, on %s, and starts with this computer.\n", c.listen)
	if print != "" {
		fmt.Fprintf(c.out, "The fingerprint of its certificate: %s\n", print)
	}
	return nil
}

// patiently is a server that is asked until it answers, with a word to whoever waits for one
// that takes long.
func (c *serverCommand) patiently(answers func() error) func() error {
	begin, told := time.Now(), false
	return func() error {
		err := answers()
		if err != nil && !told && time.Since(begin) > 10*time.Second {
			told = true
			fmt.Fprintln(c.errs, "The server does not answer yet. A new version may be bringing its database up to date, which is left to end...")
		}
		return err
	}
}

// serviceAnswers says whether the server this computer runs as a service does.
func serviceAnswers() error {
	_, _, err := answers(server.Place{Dir: sysvc.ServerDir()})
	return err
}

func answers(p server.Place) (at string, until time.Time, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return p.Answers(ctx)
}

// check is "SnmpLens server check": a container asks it now and then, and whoever watches
// over a server may.
func (c *serverCommand) check(string) error {
	p, err := c.where()
	if err != nil {
		return err
	}
	if _, err := os.Stat(p.Dir); err != nil {
		return err
	}
	if err := datadir.ActAsOwner(p.Dir); err != nil {
		return err
	}
	at, until, err := answers(p)
	if err != nil {
		// Without one it asks for, systemd does not start it.
		return cmp.Or(unopened(p.Shut), err)
	}
	fmt.Fprintf(c.out, "The server answers on %s, and its certificate is good until %s.\n", at, until.Local().Format(time.DateOnly))
	return nil
}

func (c *serverCommand) uninstall(string) error {
	if err := sysvc.UninstallServer(c.purge, server.Credentials); err != nil {
		return err
	}
	fmt.Fprintln(c.out, "The server is removed.")
	return nil
}

func (c *serverCommand) fingerprint(string) error {
	p, err := c.place()
	if err != nil {
		return err
	}
	print, err := p.Fingerprint()
	if err == nil {
		fmt.Fprintln(c.out, print)
	}
	return err
}

// withPeople is a command on the accounts.
func withPeople(do func(c *serverCommand, book people, name string) error) func(*serverCommand, string) error {
	return func(c *serverCommand, name string) error {
		p, err := c.place()
		if err != nil {
			return err
		}
		book, err := peopleOf(p)
		if err != nil {
			return err
		}
		defer book.db.Close()
		return do(c, book, name)
	}
}

func (c *serverCommand) userList(book people, _ string) error {
	list, err := book.List()
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintln(c.out, "Nobody has an account in", book.db)
		return nil
	}
	rules, err := book.Rules()
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(c.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tROLE\tSECOND FACTOR\tMAY WRITE\tMIBS\tAGENT\tSEES\tPASSWORD OF\tLAST IN")
	for _, a := range list {
		sees := "every target"
		if a.Scoped() {
			sees = fmt.Sprintf("%d group(s) of targets", len(a.Groups))
		}
		role, last, of := string(a.Role), "not signed in", "this server"
		switch a.Source {
		case accounts.FromDirectory:
			of = "the directory"
		case accounts.FromProvider:
			of = "the provider"
		}
		if a.Disabled {
			role += " (off)"
		} else if len(a.Locked(rules, time.Now())) > 0 {
			role += " (locked)"
		}
		for _, t := range a.Tokens {
			if seen := t.Seen.Local().Format(time.DateTime); last == "not signed in" || seen > last {
				last = seen
			}
		}
		fmt.Fprintf(w, "%s\t%s\t%t\t%t\t%t\t%t\t%s\t%s\t%s\n", a.Name, role, len(a.Factors) > 0, a.Writes, a.Mibs || a.Role == accounts.Admin, a.Agent, sees, of, last)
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

// say says a password that was made, and what becomes of it: the first one of a new server may
// have been chosen by whoever will use it.
func (c *serverCommand) say(name, password string, made, first bool) {
	if made {
		fmt.Fprintf(c.out, "The password of %s, which is not said again: %s\n", name, password)
	}
	if made || !first {
		fmt.Fprintf(c.out, "It is good for coming in once: %s chooses another then.\n", name)
	}
}

// add makes an account, given saying that whose it is did not choose this password.
func (b people) add(name, password string, r accounts.Rights, given bool) error {
	how := b.Add
	if given {
		how = b.Give
	}
	if err := how(name, password, r); err != nil {
		return err
	}
	return b.wrote("account.add", server.AboutAccount(name, r))
}

func (c *serverCommand) userAdd(book people, name string) error {
	password, made, err := c.password()
	if err != nil {
		return err
	}
	if err := book.add(name, password, accounts.Rights{Role: accounts.Role(c.role), Writes: c.write, Mibs: c.mibs, Agent: c.agent}, true); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "%s has an account, %s, in %s.\n", name, c.role, book.db)
	c.say(name, password, made, false)
	return nil
}

func (c *serverCommand) userSet(name string) error {
	if !c.given["role"] && !c.given["write"] && !c.given["mibs"] && !c.given["agent"] && !c.given["off"] {
		return fmt.Errorf("--role, --write, --mibs, --agent or --off says what to change; %w", errUsage)
	}
	return withPeople((*serverCommand).userChange)(c, name)
}

func (c *serverCommand) userChange(book people, name string) error {
	var is accounts.Rights
	if err := book.ChangeRights(name, func(r accounts.Rights) (accounts.Rights, error) {
		if c.given["role"] {
			r.Role = accounts.Role(c.role)
		}
		if c.given["write"] {
			r.Writes = c.write
		}
		if c.given["mibs"] {
			r.Mibs = c.mibs
		}
		if c.given["agent"] {
			r.Agent = c.agent
		}
		if c.given["off"] {
			r.Disabled = c.off
		}
		is = r
		return r, nil
	}); err != nil {
		return err
	}
	if err := book.wrote("account.rights", server.AboutAccount(name, is)); err != nil {
		return err
	}
	return c.userList(book, "")
}

func (c *serverCommand) userPassword(book people, name string) error {
	password, made, err := c.password()
	if err != nil {
		return err
	}
	if err := book.GivePassword(name, password); err != nil {
		return err
	}
	if err := book.wrote("account.password", name); err != nil {
		return err
	}
	if !made {
		fmt.Fprintf(c.out, "The password of %s is changed.\n", name)
	}
	c.say(name, password, made, false)
	return nil
}

func (c *serverCommand) userUnlock(book people, name string) error {
	if err := book.Unlock(name); err != nil {
		return err
	}
	if err := book.wrote("account.unlock", name); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "%s may be tried again from anywhere.\n", name)
	return nil
}

func (c *serverCommand) userInvite(book people, name string) error {
	code, until, err := book.Invite(name)
	if err != nil {
		return err
	}
	if err := book.wrote("account.invite", name); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "The code that lets one more computer of %s in, which is not said again: %s\nIt is good once, until %s.\n", name, code, until.Local().Format(time.DateTime))
	rules, err := book.Rules()
	if err == nil && !rules.Known {
		fmt.Fprintln(c.out, "This server lets every computer in as of now: nothing asks for it.")
	}
	return err
}

func (c *serverCommand) userFactors(book people, name string) error {
	if c.remove {
		if err := book.RemoveFactors(name); err != nil {
			return err
		}
		if err := book.wrote("account.unfactor", name); err != nil {
			return err
		}
		fmt.Fprintf(c.out, "%s comes in with a password alone, and adds another factor then if the server asks for one.\n", name)
		return nil
	}
	a, err := book.Get(name)
	if err != nil {
		return err
	}
	if len(a.Factors) == 0 {
		fmt.Fprintf(c.out, "%s has no second factor.\n", name)
		return nil
	}
	w := tabwriter.NewWriter(c.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "KIND\tNAME\tSINCE\tLAST USED")
	for _, f := range a.Factors {
		kind := f.Kind
		if f.Kind == accounts.ByKey {
			kind = "security key"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", kind, cmp.Or(f.Name, "-"), f.Made.Local().Format(time.DateTime), f.Seen.Local().Format(time.DateTime))
	}
	if err := w.Flush(); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "Codes written down that are left: %d\n", a.Recovery)
	return nil
}

func (c *serverCommand) userRemove(book people, name string) error {
	if err := book.Remove(name); err != nil {
		return err
	}
	if err := book.wrote("account.remove", name); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "%s has no account any more.\n", name)
	return nil
}
