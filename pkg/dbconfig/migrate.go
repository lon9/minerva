package dbconfig

import (
	"context"
	"net/url"
	"strings"
)

// MigrateWithContext runs migrate(databaseURL), a db/<service>.Migrate that
// takes no context, so that a cancelled ctx (SIGTERM, Ctrl-C) is honoured:
// golang-migrate can sit in a blocking advisory-lock wait with no timeout, and
// without this a process with a signal handler installed would ignore the
// signal until it is SIGKILLed. If ctx ends first the migration is abandoned in
// its goroutine, which is fine for a short-lived migrate Job: the caller
// returns and the process exits.
//
// The migrate functions echo the URL they could not parse, and the caller logs
// the error, so the URL's password is scrubbed from the returned message.
func MigrateWithContext(ctx context.Context, databaseURL string, migrate func(databaseURL string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- migrate(databaseURL) }()
	select {
	case err := <-done:
		return RedactPassword(err, databaseURL)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// redactedError carries a message with the database password removed. Unwrap
// still reaches the original so errors.Is / errors.As keep working; the original
// is not part of the message.
type redactedError struct {
	msg string
	err error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.err }

// RedactPassword replaces the password of databaseURL's userinfo, in raw,
// URL-escaped and decoded forms, with REDACTED. It works on the string rather
// than url.Parse because the URLs that fail to migrate are often the ones that
// do not parse.
func RedactPassword(err error, databaseURL string) error {
	if err == nil {
		return nil
	}
	password := passwordOf(databaseURL)
	if password == "" {
		return err
	}
	forms := []string{password, url.QueryEscape(password), url.PathEscape(password)}
	if decoded, decodeErr := url.PathUnescape(password); decodeErr == nil {
		forms = append(forms, decoded)
	}
	msg := err.Error()
	for _, form := range forms {
		msg = strings.ReplaceAll(msg, form, "REDACTED")
	}
	return &redactedError{msg: msg, err: err}
}

// passwordOf returns the raw password in scheme://user:password@host/..., or "".
func passwordOf(databaseURL string) string {
	_, rest, found := strings.Cut(databaseURL, "://")
	if !found {
		return ""
	}
	authority, _, _ := strings.Cut(rest, "/")
	at := strings.LastIndex(authority, "@")
	if at < 0 {
		return ""
	}
	_, password, _ := strings.Cut(authority[:at], ":")
	return password
}
