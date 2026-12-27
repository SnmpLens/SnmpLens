//go:build !linux && !darwin && !windows

package dhcp

import "context"

func given(context.Context) []Given { return nil }
