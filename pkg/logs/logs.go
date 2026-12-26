// Package logs is what SnmpLens says of itself while it runs, line by line, each with how much
// it matters. A window writes it on its standard error, as any program does. A server is a
// service, whose log is read by somebody else, somewhere else: New makes it lines a program can
// read, which journald sorts by priority, and keeps the newest for its administrators.
package logs

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
)

// Errorf says that something is lost, or does not work until somebody sees to it.
func Errorf(format string, args ...any) { say(slog.LevelError, format, args...) }

// Warnf says that something went wrong, and SnmpLens goes on.
func Warnf(format string, args ...any) { say(slog.LevelWarn, format, args...) }

// Infof says what SnmpLens does.
func Infof(format string, args ...any) { say(slog.LevelInfo, format, args...) }

// Debugf says what happens too often to be read, but by who looks for something.
func Debugf(format string, args ...any) { say(slog.LevelDebug, format, args...) }

// say writes one line, whatever a device or a person wrote: with the line breaks of it, they would
// write lines of their own.
func say(level slog.Level, format string, args ...any) {
	l, ctx := slog.Default(), context.Background()
	if !l.Enabled(ctx, level) {
		return
	}
	text := strings.ReplaceAll(fmt.Sprintf(format, args...), "\r", "")
	l.Log(ctx, level, strings.ReplaceAll(text, "\n", " | "))
}

// Say writes one line with what it is about, as name and value one after the other: what a
// program looks for, where a text would have to be taken apart.
func Say(level slog.Level, text string, about ...string) {
	l, ctx := slog.Default(), context.Background()
	if !l.Enabled(ctx, level) {
		return
	}
	attrs := make([]any, 0, len(about))
	for i := 0; i+1 < len(about); i += 2 {
		if about[i+1] == "" {
			continue // there is nothing to say of it
		}
		value := strings.ReplaceAll(strings.ReplaceAll(about[i+1], "\r", ""), "\n", " | ")
		attrs = append(attrs, slog.String(about[i], value))
	}
	l.Log(ctx, level, text, attrs...)
}

// LevelOf is the level a person names, whatever the case.
func LevelOf(name string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "debug":
		return slog.LevelDebug, nil
	case "", "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return 0, fmt.Errorf("%q is no level of a log: debug, info, warn and error are", name)
}
