//go:build !linux && !windows

package fido

import "context"

// Supported says that SnmpLens uses the security keys of this computer.
func Supported() bool { return false }

func Make(context.Context, Request) (Answer, error) { return Answer{}, ErrNotHere }
func Sign(context.Context, Request) (Answer, error) { return Answer{}, ErrNotHere }
