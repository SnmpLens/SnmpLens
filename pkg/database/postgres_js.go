package database

import (
	"context"
	"errors"
)

func openPostgres(context.Context, string) (*DB, error) {
	return nil, errors.New("a page reaches no database server")
}

func refusedByPostgres(error) bool { return false }

func Away(err error) bool { return errors.Is(err, ErrAway) }

func postgresIs(string) (string, error) {
	return "", errors.New("a page reaches no database server")
}
