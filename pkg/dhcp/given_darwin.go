package dhcp

import (
	"context"
	"os/exec"
	"time"
)

// given asks the system's own client what it was sent, on each card.
func given(ctx context.Context) []Given {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var out []Given
	for _, c := range cards() {
		text, err := exec.CommandContext(ctx, "/usr/sbin/ipconfig", "getpacket", c.Name).Output()
		if err != nil {
			continue // an address that was not given
		}
		if g, ok := packet(c.Name, string(text)); ok {
			out = append(out, g)
		}
	}
	return out
}
