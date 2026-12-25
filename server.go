//go:build !js

package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/demo"
	"SnmpLens/pkg/updater"
)

// serve is "SnmpLens server": this application with no window, for the windows of
// several people (design/server.md). The prototype's: not in the help.
//
//	SnmpLens server --data-dir DIR [--listen HOST:PORT] [--demo]
//	SnmpLens server --data-dir DIR user NAME reader|operator|admin   (password on stdin)
func serve(args []string) int {
	fs := flag.NewFlagSet("server", flag.ContinueOnError)
	dir := fs.String("data-dir", "", "where the server keeps everything; required")
	listen := fs.String("listen", "127.0.0.1:7161", "where windows connect")
	bench := fs.Bool("demo", false, "fill an empty server with eight simulated devices")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := serveIn(*dir, *listen, *bench, fs.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "SnmpLens:", err)
		return 1
	}
	return 0
}

func serveIn(dir, listen string, bench bool, rest []string) error {
	if dir == "" {
		return fmt.Errorf("--data-dir is required: a server never shares the directory of an account's own SnmpLens")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	home := filepath.Join(dir, "SnmpLens")
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	// The application asks the system for its directory, in six places: this
	// is what it asks on Linux.
	if err := os.Setenv("XDG_CONFIG_HOME", dir); err != nil {
		return err
	}
	book := accounts.Open(home)
	if len(rest) == 3 && rest[0] == "user" {
		password, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil {
			return err
		}
		return book.Set(rest[1], accounts.Role(rest[2]), strings.TrimRight(password, "\r\n"))
	}
	if len(rest) > 0 {
		return fmt.Errorf("what is %q?", strings.Join(rest, " "))
	}
	empty, err := book.Empty()
	if err != nil {
		return err
	}
	if empty {
		// Never one that everybody knows: made here, said once.
		password := rand.Text()
		if err := book.Set("admin", accounts.Admin, password); err != nil {
			return err
		}
		fmt.Printf("The first account is admin, with this password, which is not said again: %s\n", password)
	}
	cert, print, err := app.ServerCertificate(home)
	if err != nil {
		return err
	}
	l, err := tls.Listen("tcp", listen, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}})
	if err != nil {
		return err
	}
	a, life := app.New(app.Options{MIBs: mibs, Presets: presets, Serves: true})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	life.Start(ctx, app.NoDesktop{})
	defer life.Stop()
	if bench && len(a.ListSimulatedDevices()) == 0 {
		g := life.GeneralSettings()
		g.Port = 1161
		if err := life.SaveGeneralSettings(g); err != nil {
			return err
		}
		if err := demo.Make(a, life, demo.Bench{Traps: 1162, At: func(i int) (string, int) { return fmt.Sprintf("127.0.7.%d", i+1), 1161 }}); err != nil {
			return err
		}
	}
	fmt.Printf("Listening on %s\nThe certificate's fingerprint: %s\n", l.Addr(), print)
	go func() {
		<-ctx.Done()
		l.Close()
	}()
	return life.ServeTeam(l, book, updater.Version)
}

// joined is the server the arguments name, taken out of them, nil for none:
// --server user@host:port --fingerprint SHA256, the password in
// SNMPLENS_PASSWORD, and SNMPLENS_DELAY for the distance to pretend.
func joined(args []string) (*app.ServerAddress, error) {
	var s, print string
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "--server":
			s = args[i+1]
		case "--fingerprint":
			print = args[i+1]
		}
	}
	if s == "" {
		return nil, nil
	}
	at, err := app.ParseServer(s)
	if err != nil {
		return nil, err
	}
	at.Fingerprint, at.Password = print, os.Getenv("SNMPLENS_PASSWORD")
	if d, err := time.ParseDuration(os.Getenv("SNMPLENS_DELAY")); err == nil {
		at.Delay = d / 2
		log.Printf("the server is %v away, there and back", d)
	}
	_, _, err = net.SplitHostPort(at.Address)
	return &at, err
}
