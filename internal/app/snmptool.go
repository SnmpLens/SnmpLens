package app

import (
	"context"
	"errors"
	"slices"
	"time"

	"SnmpLens/pkg/snmpdiag"
)

// snmpTools say why a device does not answer (design/advanced-tools.md).
type snmpTools interface {
	// DiagnoseSNMP asks a device what there is to ask of it over SNMP, as whom q says, and
	// writes nothing to it. It gives what it has so far whenever there is more.
	DiagnoseSNMP(ctx context.Context, q SNMPDiagnosis, said func(snmpdiag.Report)) (snmpdiag.Report, error)
}

// SNMPDiagnosis is a device, and whom to ask it as.
type SNMPDiagnosis struct {
	Target string `json:"target"`
	// Whose is a word of pkg/snmpdiag. The identifiers of a target, a profile and the
	// defaults are looked up where they are kept, and only those typed are here.
	Whose     string  `json:"whose"`
	Profile   string  `json:"profile,omitempty"` // its ID
	Version   string  `json:"version,omitempty"`
	Community string  `json:"community,omitempty"`
	V3        V3Block `json:"v3"`
}

// Why a device cannot be asked as somebody.
var (
	ErrNoSuchTarget  = errors.New("this address is not in the list of targets, and has no identifiers of its own")
	ErrNoSuchProfile = errors.New("this credential profile is gone")
	// ErrKeptThere is a window of a team that would ask from its own computer with what
	// never leaves the server.
	ErrKeptThere = errors.New("the server keeps these identifiers and gives them to nobody: ask from the server, or type some")
)

// diagnosis is what q comes to: the identifiers it names, opened, with the port, the wait and
// the size of a walk of the target when it is one.
func (a *App) diagnosis(q SNMPDiagnosis) (snmpdiag.Request, error) {
	d, err := a.readSettings()
	if err != nil {
		return snmpdiag.Request{}, err
	}
	id, profiles := targetIdentity(d, q.Target), profilesOf(d)
	r := snmpdiag.Request{Target: q.Target, Port: id.Port, Wait: time.Duration(id.Timeout) * time.Second, Walk: id.Repetitions, Whose: q.Whose, Disabled: versionsOffOf(d)}
	named := func(ref string) (i int) {
		if i = slices.IndexFunc(profiles, func(p profile) bool { return p.ID == ref }); i >= 0 {
			r.Whose, r.Name = snmpdiag.WhoseProfile, profiles[i].Name
		}
		return i
	}
	switch q.Whose {
	case snmpdiag.WhoseOwn:
		if readTargetBook(d).index(q.Target) < 0 {
			return r, ErrNoSuchTarget
		}
		// It may have none of its own: the report says whose they are in the end.
		if id.Ref == "default" {
			r.Whose = snmpdiag.WhoseDefaults
		} else if id.Ref != "" {
			named(id.Ref)
		}
	case snmpdiag.WhoseProfile:
		i := named(q.Profile)
		if i < 0 {
			return r, ErrNoSuchProfile
		}
		id = profiles[i].over(id)
	case snmpdiag.WhoseDefaults:
		def := defaultIdentity(d)
		id.SnmpVersion, id.Community, id.V3 = def.SnmpVersion, def.Community, def.V3
	default:
		r.Whose, r.Version, r.Community = snmpdiag.WhoseTyped, q.Version, q.Community
		r.V3 = identity{V3: q.V3}.v3()
		return r, nil
	}
	if slices.ContainsFunc([]string{id.Community, id.V3.AuthPass, id.V3.PrivPass}, KeptByServer) {
		return r, ErrKeptThere
	}
	if id, err = a.open(id); err != nil {
		return r, err
	}
	if r.Version = id.SnmpVersion; r.Version == "" {
		r.Version = "v2c"
	}
	r.Community, r.V3 = id.Community, id.v3()
	return r, nil
}

func (a *App) diagnose(ctx context.Context, q SNMPDiagnosis, said func(snmpdiag.Report)) (snmpdiag.Report, error) {
	r, err := a.diagnosis(q)
	if err != nil {
		return snmpdiag.Report{}, err
	}
	return snmpdiag.Diagnose(ctx, r, said)
}

func (o ownTools) DiagnoseSNMP(ctx context.Context, q SNMPDiagnosis, said func(snmpdiag.Report)) (snmpdiag.Report, error) {
	return o.a.diagnose(ctx, q, said)
}

// DeviceDiagnose asks a target of the list, with its own identifiers and no others: they are
// never said, and whoever asks sees that target.
func (x *Answerer) DeviceDiagnose(ctx context.Context, target string, each func(snmpdiag.Report)) (snmpdiag.Report, error) {
	if _, err := x.listed(target); err != nil {
		return snmpdiag.Report{}, err
	}
	end, err := x.t.tools.begin(x.who().Name, toolsEach)
	if err != nil {
		return snmpdiag.Report{}, err
	}
	defer end()
	return x.t.a.diagnose(ctx, SNMPDiagnosis{Target: target, Whose: snmpdiag.WhoseOwn}, each)
}

// TeamDiagnose asks any address, with any identifiers: an administrator's, as trying some is.
func (x *Answerer) TeamDiagnose(ctx context.Context, q SNMPDiagnosis, each func(snmpdiag.Report)) (snmpdiag.Report, error) {
	return anywhere(x, func() (snmpdiag.Report, error) { return x.t.a.diagnose(ctx, q, each) })
}

func (s serverTools) DiagnoseSNMP(ctx context.Context, q SNMPDiagnosis, said func(snmpdiag.Report)) (snmpdiag.Report, error) {
	if q.Whose == snmpdiag.WhoseOwn {
		return farReport(ctx, s.t, "DeviceDiagnose", q.Target, said)
	}
	return farReport(ctx, s.t, "TeamDiagnose", q, said)
}
