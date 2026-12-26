package database

import (
	"errors"
	"net/url"
)

// WithPassword is a database server's address with the password to it, which is often given
// apart so that nobody reads it with the rest.
func WithPassword(address, password string) (string, error) {
	u, err := url.Parse(address)
	if err != nil || !IsServer(address) {
		return "", errAddress // the parser's own error quotes the address
	}
	u.User = url.UserPassword(u.User.Username(), password)
	return u.String(), nil
}

var errAddress = errors.New("the database's address cannot be read: it is postgres://USER:PASSWORD@HOST:PORT/NAME, a character of the password that is neither a letter nor a digit written %XX")
