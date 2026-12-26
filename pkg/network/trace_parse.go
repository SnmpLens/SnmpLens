package network

import (
	"bufio"
	"regexp"
	"strconv"
	"strings"

	"SnmpLens/pkg/netaddr"
)

// What the systems' traceroute programs write, read apart from running them: the tests give
// both families' recorded output, on every system.

// firstLine keeps an error to one line: these tools print a paragraph.
func firstLine(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return s[:i]
	}
	return s
}

// parseWindowsTraceroute parses Windows tracert output.
// Format: "  1     1 ms     1 ms     1 ms  192.168.1.1"
func parseWindowsTraceroute(scanner *bufio.Scanner, emit func(TracerouteHop)) []TracerouteHop {
	hopRe := regexp.MustCompile(`^\s*(\d+)\s+(.+)$`)
	rttRe := regexp.MustCompile(`(\d+)\s*ms|\*`)

	var hops []TracerouteHop
	for scanner.Scan() {
		line := scanner.Text()
		m := hopRe.FindStringSubmatch(line)
		if len(m) < 3 {
			continue
		}

		hopNum, _ := strconv.Atoi(m[1])
		rest := m[2]

		// Extract RTTs
		rttMatches := rttRe.FindAllString(rest, 3)
		rtts := formatRTTs(rttMatches)

		// The last address on the line, in either family.
		ip := netaddr.LastAddressIn(rest)

		hop := TracerouteHop{
			Hop:     hopNum,
			IP:      ip,
			RTT1:    rtts[0],
			RTT2:    rtts[1],
			RTT3:    rtts[2],
			Timeout: rtts[0] == "*" && rtts[1] == "*" && rtts[2] == "*",
		}
		hops = append(hops, hop)
		emit(hop)
	}
	return hops
}

// parseUnixTraceroute parses Linux/macOS traceroute output.
// Format: " 1  192.168.1.1  1.234 ms  0.987 ms  1.123 ms"
func parseUnixTraceroute(scanner *bufio.Scanner, emit func(TracerouteHop)) []TracerouteHop {
	hopRe := regexp.MustCompile(`^\s*(\d+)\s+(.+)$`)
	rttRe := regexp.MustCompile(`([\d.]+)\s*ms|\*`)

	var hops []TracerouteHop
	for scanner.Scan() {
		line := scanner.Text()
		m := hopRe.FindStringSubmatch(line)
		if len(m) < 3 {
			continue
		}

		hopNum, _ := strconv.Atoi(m[1])
		rest := m[2]

		// The last address on the line, in either family.
		ip := netaddr.LastAddressIn(rest)

		// Extract RTTs
		rttMatches := rttRe.FindAllStringSubmatch(rest, 3)
		rtts := []string{"*", "*", "*"}
		for i, rm := range rttMatches {
			if i >= 3 {
				break
			}
			if len(rm) > 1 && rm[1] != "" {
				rtts[i] = rm[1] + " ms"
			}
		}

		hop := TracerouteHop{
			Hop:     hopNum,
			IP:      ip,
			RTT1:    rtts[0],
			RTT2:    rtts[1],
			RTT3:    rtts[2],
			Timeout: rtts[0] == "*" && rtts[1] == "*" && rtts[2] == "*",
		}
		hops = append(hops, hop)
		emit(hop)
	}
	return hops
}

func formatRTTs(matches []string) [3]string {
	rtts := [3]string{"*", "*", "*"}
	for i, m := range matches {
		if i >= 3 {
			break
		}
		m = strings.TrimSpace(m)
		if m == "*" {
			continue
		}
		// Already contains "ms", keep as-is
		if strings.Contains(m, "ms") {
			rtts[i] = m
		} else {
			rtts[i] = m + " ms"
		}
	}
	return rtts
}
