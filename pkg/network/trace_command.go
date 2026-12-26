//go:build !linux && !js

package network

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"os/exec"
	"runtime"
	"strings"
)

// trace runs the system's own program, which Windows and macOS both come with, and reads
// what it writes.
func trace(ctx context.Context, target string, each func(TracerouteHop)) error {
	var cmd *exec.Cmd
	switch {
	case runtime.GOOS == "windows":
		// tracert reads the family from the address itself.
		cmd = exec.CommandContext(ctx, "tracert", "-d", "-w", "2000", target)
	case runtime.GOOS == "darwin" && isIPv6Target(target):
		// macOS ships traceroute as IPv4-only and puts v6 in a SEPARATE
		// binary; asking traceroute for an IPv6 address there just fails.
		cmd = exec.CommandContext(ctx, "traceroute6", "-n", "-w", "2", target)
	default:
		cmd = exec.CommandContext(ctx, "traceroute", "-n", "-w", "2", target)
	}
	withoutConsole(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("traceroute pipe: %w", err)
	}
	// Captured so a failure can say why. Windows tracert writes its
	// "cannot resolve" message to stdout, so the count of hops below covers
	// that case too.
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("traceroute start: %w", err)
	}

	read := parseUnixTraceroute
	if runtime.GOOS == "windows" {
		read = parseWindowsTraceroute
	}
	hops := read(bufio.NewScanner(stdout), each)

	// The error, not just the hops: one that started and failed — an unknown name, no
	// permission — would otherwise show nothing at all with nothing to explain it.
	waitErr := cmd.Wait()
	if len(hops) == 0 {
		detail := strings.TrimSpace(stderr.String())
		switch {
		case detail != "":
			return fmt.Errorf("traceroute failed: %s", firstLine(detail))
		case waitErr != nil:
			return fmt.Errorf("traceroute failed: %w", waitErr)
		}
	}
	return nil
}

// isIPv6Target reports whether a traceroute should go over IPv6.
//
// Resolved, not just parsed: a hostname with only a AAAA record needs
// traceroute6 on macOS exactly as much as a literal does, and the name gives
// no hint of that.
func isIPv6Target(target string) bool {
	if ip := net.ParseIP(strings.Split(target, "%")[0]); ip != nil {
		return ip.To4() == nil
	}
	addr, err := net.ResolveIPAddr("ip", target)
	return err == nil && addr.IP.To4() == nil
}
