//go:build !linux && !windows && !darwin

package native

// noNotifier is a system this window knows no notifications of.
type noNotifier struct{}

func systemNotifier([]byte) notifier { return noNotifier{} }

func (noNotifier) Notify(title, body string, sound bool) error { return nil }
