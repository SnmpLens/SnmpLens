package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/clocks"
	"SnmpLens/pkg/devicesheet"
	"SnmpLens/pkg/snmpdiag"
	"SnmpLens/pkg/traffic"
)

// What the agent asks of a granted device beside its objects: why it does not answer, what
// time it says it is, and its sheet. They are the window's own readings, with the
// identifiers the device has and no others (design/mcp.md, step 11).

const (
	// eachAtOnce is how many devices or addresses are looked into at once.
	eachAtOnce = 4
	// clocksAtOnce is how many devices are asked the time at once: three small questions.
	clocksAtOnce = 16
	// sheetTrafficOver is the time between the two readings of the interfaces that say what
	// goes through them.
	sheetTrafficOver = 5 * time.Second
)

// AgentDiagnosis is what a diagnosis found of a device.
type AgentDiagnosis struct {
	snmpdiag.Report
	// Stopped is why it does not answer when SnmpLens knows it: it is a simulated device
	// nobody started.
	Stopped string
}

// Diagnose says why a granted device does not answer, or answers badly, and when that was
// looked into. In a team the server asks, as it asks it everything.
func (r *AgentReader) Diagnose(ctx context.Context, name string, fresh bool) (AgentDiagnosis, time.Time, error) {
	dev, err := r.Device(name)
	if err != nil {
		return AgentDiagnosis{}, time.Time{}, err
	}
	if err := r.openSecrets(); err != nil {
		return AgentDiagnosis{}, time.Time{}, err
	}
	return scanned(ctx, &r.each, fmt.Sprintf("diagnose %q", dev.Address), fresh, func(ctx context.Context) (AgentDiagnosis, error) {
		rep, err := r.tools().DiagnoseSNMP(ctx, SNMPDiagnosis{Target: dev.Address, Whose: snmpdiag.WhoseOwn}, func(snmpdiag.Report) {})
		out := AgentDiagnosis{Report: rep}
		if err == nil && rep.Spoken() == nil {
			if why := r.stoppedDevice(dev.Address); why != nil {
				out.Stopped = why.Error()
			}
		}
		return out, err
	})
}

// AgentClock is what a device says of its clock, or why it said nothing.
type AgentClock struct {
	Clock *clocks.Clock
	Err   string
}

// Clocks asks granted devices what time it is, compared with this computer's clock. Asked
// again, a clock is read again: what it showed a while ago is no answer.
func (r *AgentReader) Clocks(ctx context.Context, devices []string, fresh bool) (map[string]AgentClock, time.Time, error) {
	addresses, err := r.addressesOf(devices)
	if err != nil {
		return nil, time.Time{}, err
	}
	if err := r.openSecrets(); err != nil {
		return nil, time.Time{}, err
	}
	return scanned(ctx, &r.each, fmt.Sprintf("clocks %q", addresses), fresh, func(ctx context.Context) (map[string]AgentClock, error) {
		l := &Lifecycle{a: r.a}
		return forEach(ctx, addresses, clocksAtOnce, func(ctx context.Context, a string) (c AgentClock) {
			// A panic on this goroutine would end the process.
			defer func() {
				if recover() != nil {
					c.Err = "SnmpLens failed on this device"
				}
			}()
			var err error
			if c.Clock, err = l.ReadClock(ctx, a); err != nil {
				c.Err = err.Error()
				if c.Clock == nil {
					if why := r.stoppedDevice(a); why != nil {
						c.Err = why.Error()
					}
				}
			}
			return c
		})
	})
}

// AgentSheet is a part of a device's sheet.
type AgentSheet struct {
	devicesheet.Sheet
	// Rates are what goes through each interface, by ifIndex.
	Rates map[int]traffic.Rate
	// Failed is why a part was not read to its end, by section.
	Failed map[devicesheet.Section]string
}

// DeviceSheet reads some sections of a granted device's sheet. A device silent on what it is
// asked first is an error; one that fails later keeps what it gave.
func (r *AgentReader) DeviceSheet(ctx context.Context, name string, sections []devicesheet.Section, fresh bool) (AgentSheet, time.Time, error) {
	dev, err := r.Device(name)
	if err != nil {
		return AgentSheet{}, time.Time{}, err
	}
	if err := r.openSecrets(); err != nil {
		return AgentSheet{}, time.Time{}, err
	}
	return scanned(ctx, &r.each, fmt.Sprintf("sheet %q %v", dev.Address, sections), fresh, func(ctx context.Context) (AgentSheet, error) {
		l := &Lifecycle{a: r.a}
		out := AgentSheet{Failed: map[devicesheet.Section]string{}}
		for i, s := range sections {
			part, err := l.ReadDevice(ctx, dev.Address, "", s)
			if err != nil && ctx.Err() != nil {
				return out, ctx.Err()
			}
			if err != nil {
				if i == 0 && !part.Has(s) {
					if why := r.stoppedDevice(dev.Address); why != nil {
						err = why
					}
					return out, err
				}
				out.Failed[s] = err.Error()
			}
			out.Take(s, part)
		}
		if slices.Contains(sections, devicesheet.Interfaces) && out.Interfaces != nil && out.Interfaces.Reading != nil {
			out.Rates = l.sheetRates(ctx, dev.Address, out.Interfaces.Reading)
		}
		return out, nil
	})
}

// sheetRates reads the interfaces a second time, for what went through them since before.
func (l *Lifecycle) sheetRates(ctx context.Context, device string, before *traffic.Reading) map[int]traffic.Rate {
	select {
	case <-time.After(sheetTrafficOver):
	case <-ctx.Done():
		return nil
	}
	again, err := l.ReadDevice(ctx, device, "", devicesheet.Interfaces)
	if err != nil || again.Interfaces == nil {
		return nil
	}
	out := map[int]traffic.Rate{}
	for _, rate := range traffic.Between(before, again.Interfaces.Reading) {
		out[rate.Index] = rate
	}
	return out
}

// tools are those of this computer, whatever the window works on: what they reach is allowed
// here, by a list that is kept here. The diagnostic of a target is not theirs in a team: the
// server has the identifiers, and asks.
func (r *AgentReader) tools() NetTools {
	if r.a.team != nil {
		return agentTools{ownTools{r.a}, serverTools{r.a.team}}
	}
	return ownTools{r.a}
}

type agentTools struct {
	NetTools
	server snmpTools
}

func (t agentTools) DiagnoseSNMP(ctx context.Context, q SNMPDiagnosis, said func(snmpdiag.Report)) (snmpdiag.Report, error) {
	if q.Whose != snmpdiag.WhoseOwn {
		return snmpdiag.Report{}, errors.New("a device is asked with its own identifiers")
	}
	r, err := t.server.DiagnoseSNMP(ctx, q, said)
	if errors.Is(err, team.NotYours) {
		err = errors.New("a diagnosis takes an operator's rights on this server, and the person is a reader there: an administrator gives them")
	}
	return r, err
}
