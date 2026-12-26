//go:build !js

package database

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/stdlib"
)

const (
	// postgresConnections is how many a server takes of the hundred PostgreSQL gives by
	// default, that others may be sharing.
	postgresConnections = 12
	// oldestPostgres is the oldest major version the statements are written for.
	oldestPostgres = 14
)

func openPostgres(ctx context.Context, address string) (*DB, error) {
	config, at, err := postgresAt(address)
	if err != nil {
		return nil, err
	}
	pool := stdlib.OpenDB(*config, stdlib.OptionAfterConnect(func(_ context.Context, c *pgx.Conn) error {
		// A time is given back in the zone of this computer otherwise, and every one that
		// is written here is in UTC.
		c.TypeMap().RegisterType(&pgtype.Type{Name: "timestamptz", OID: pgtype.TimestamptzOID,
			Codec: &pgtype.TimestamptzCodec{ScanLocation: time.UTC}})
		return nil
	}))
	pool.SetMaxOpenConns(postgresConnections)
	pool.SetMaxIdleConns(postgresConnections / 2)
	pool.SetConnMaxIdleTime(5 * time.Minute)

	d := opened(Postgres, at, pool)
	if err := d.arrive(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return d, nil
}

// arrive waits for the server to answer: one started with this program may still be making
// its first tables. What waiting does not change, a password that is wrong or a
// certificate that is not trusted, is said at once.
func (d *DB) arrive(ctx context.Context) error {
	for {
		var version int
		err := d.pool.QueryRowContext(ctx, `SELECT current_setting('server_version_num')::int / 10000`).Scan(&version)
		switch {
		case err == nil && version < oldestPostgres:
			return fmt.Errorf("%s is PostgreSQL %d, and SnmpLens needs %d or later", d.at, version, oldestPostgres)
		case err == nil:
			return nil
		case !Away(err) || ctx.Err() != nil:
			return fmt.Errorf("the database %s cannot be opened: %w", d.at, advised(err))
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

func postgresIs(address string) (string, error) {
	_, at, err := postgresAt(address)
	return at, err
}

// postgresAt reads an address, and gives what it is called without its password.
func postgresAt(address string) (*pgx.ConnConfig, string, error) {
	u, err := url.Parse(address)
	if err != nil {
		return nil, "", errAddress // its own quotes the address, and the password with it
	}
	asked := u.Query()
	if asked.Get("sslmode") == "" && os.Getenv("PGSSLMODE") == "" && !onThisComputer(u, asked.Get("host")) {
		// Its own default tries TLS and goes on in clear when it is refused, saying nothing.
		u.RawQuery = strings.TrimPrefix(u.RawQuery+"&sslmode=verify-full", "&")
	}
	config, err := pgx.ParseConfig(u.String())
	if err != nil {
		return nil, "", fmt.Errorf("the database's address cannot be used: %w", withoutAddress(err))
	}
	name, at := config.Database, config.Host
	if schema := config.RuntimeParams["search_path"]; schema != "" {
		name += " (" + schema + ")" // two of them are two places
	}
	if config.Port != 0 && !strings.HasPrefix(at, "/") {
		at = net.JoinHostPort(at, fmt.Sprint(config.Port))
	}
	at = name + " on " + at
	if config.RuntimeParams["application_name"] == "" {
		config.RuntimeParams["application_name"] = "SnmpLens"
	}
	config.RuntimeParams["timezone"] = "UTC"
	wait := config.ConnectTimeout
	if wait <= 0 {
		wait = 10 * time.Second
	}
	// A database whose computer was unplugged says nothing, and what was asked of it would
	// wait a quarter of an hour.
	dial := net.Dialer{Timeout: wait, Control: giveUpAfter(30 * time.Second),
		KeepAliveConfig: net.KeepAliveConfig{Enable: true, Idle: 15 * time.Second, Interval: 5 * time.Second, Count: 3}}
	config.DialFunc = dial.DialContext
	return config, at, nil
}

// onThisComputer says whether nothing of what is said to the database leaves the computer.
func onThisComputer(u *url.URL, host string) bool {
	if host == "" {
		host = u.Hostname()
	}
	if host == "" || host == "localhost" || strings.HasPrefix(host, "/") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// withoutAddress is what an address was refused for: its error quotes it, and takes out the
// password it recognises.
func withoutAddress(err error) error {
	var e *pgconn.ParseConfigError
	if errors.As(err, &e) {
		if why := errors.Unwrap(e); why != nil {
			return why
		}
		return errors.New("it is not written as one")
	}
	return err
}

// advised adds what to do to an error of TLS, which only names itself.
func advised(err error) error {
	var unknown x509.UnknownAuthorityError
	var name x509.HostnameError
	var record tls.RecordHeaderError
	switch {
	case errors.As(err, &unknown), errors.As(err, &name):
		return fmt.Errorf("%w (its certificate is checked: give the authority that signed it with sslrootcert=FILE in the address, or say sslmode=require to use TLS without checking who answers)", err)
	case errors.As(err, &record), strings.Contains(err.Error(), "server refused TLS connection"):
		return fmt.Errorf("%w (it has no TLS, and what is kept in it would cross the network in clear: say sslmode=disable in the address where that network is yours alone)", err)
	}
	return err
}

func refusedByPostgres(err error) bool {
	var e *pgconn.PgError
	// 22 is a value a column cannot hold, 23 a rule of the tables.
	return errors.As(err, &e) && (strings.HasPrefix(e.Code, "22") || strings.HasPrefix(e.Code, "23"))
}

// Away says that the database could not be reached, or is stopping or starting: nothing is
// wrong with what was asked, which may be asked again.
func Away(err error) bool {
	if errors.Is(err, ErrAway) {
		return true
	}
	var e *pgconn.PgError
	if errors.As(err, &e) {
		switch {
		case strings.HasPrefix(e.Code, "08"), e.Code == "53300", // a connection's, none left
			strings.HasPrefix(e.Code, "57P"): // being stopped, or started
			return true
		}
		return false
	}
	var unknown x509.UnknownAuthorityError
	var name x509.HostnameError
	if errors.As(err, &unknown) || errors.As(err, &name) {
		return false
	}
	var network net.Error
	return errors.Is(err, driver.ErrBadConn) || errors.Is(err, sql.ErrConnDone) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed) || errors.As(err, &network) || pgconn.SafeToRetry(err)
}
