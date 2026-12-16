//go:build !linux && !windows && !darwin

package screenreader

func active() bool { return false }
