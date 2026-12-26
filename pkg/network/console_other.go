//go:build !windows && !linux && !js

package network

import "os/exec"

func withoutConsole(*exec.Cmd) {}
