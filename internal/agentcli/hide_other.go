//go:build !windows

package agentcli

import "os/exec"

func hide(*exec.Cmd) {}
