package snmpdiag

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/gosnmp/gosnmp"
)

// maxAnswer is what this computer says it takes in one answer: the most a UDP datagram has.
const maxAnswer = 65507

// clock is an SNMPv3 engine as its last answer said it was.
type clock struct {
	id    string
	boots uint32
	secs  uint32
	at    time.Time
}

// now is the engine's time, which a message has to have within 150 seconds.
func (c clock) now() uint32 { return c.secs + uint32(max(time.Since(c.at), 0)/time.Second) }

// voice is one way to ask: a version, and who asks.
type voice struct {
	version   gosnmp.SnmpVersion
	community string

	// In SNMPv3 the user, whose keys were made for the engine, the level it asks at, which
	// may be under its own, and the context.
	user    *gosnmp.UsmSecurityParameters
	level   gosnmp.SnmpV3MsgFlags
	context string
	engine  clock
}

// question is what to ask for.
type question struct {
	kind  gosnmp.PDUType
	names []string
	// values is how many a GETBULK asks for after each name.
	values int
}

func get(names ...string) question { return question{kind: gosnmp.GetRequest, names: names} }
func next(name string) question {
	return question{kind: gosnmp.GetNextRequest, names: []string{name}}
}

// security is the user as a message at the level has it: nothing of what is above it.
func (v *voice) security() *gosnmp.UsmSecurityParameters {
	sp := &gosnmp.UsmSecurityParameters{UserName: v.user.UserName, AuthoritativeEngineID: v.engine.id,
		AuthenticationProtocol: gosnmp.NoAuth, PrivacyProtocol: gosnmp.NoPriv}
	if v.level&gosnmp.AuthNoPriv != 0 {
		sp.AuthenticationProtocol, sp.SecretKey = v.user.AuthenticationProtocol, v.user.SecretKey
	}
	if v.level&gosnmp.AuthPriv == gosnmp.AuthPriv {
		sp.PrivacyProtocol, sp.PrivacyKey = v.user.PrivacyProtocol, v.user.PrivacyKey
	}
	return sp
}

// newID numbers a question: what comes back with another is no answer to it.
func newID() uint32 {
	var b [4]byte
	_, _ = rand.Read(b[:]) // never fails
	return max(binary.BigEndian.Uint32(b[:])&0x7fffffff, 1)
}

// message is a question as it leaves, and its number.
func (v *voice) message(q question) (uint32, []byte, error) {
	id := newID()
	p := &gosnmp.SnmpPacket{Version: v.version, Community: v.community, PDUType: q.kind, RequestID: id}
	for _, n := range q.names {
		p.Variables = append(p.Variables, gosnmp.SnmpPDU{Name: n, Type: gosnmp.Null})
	}
	if q.kind == gosnmp.GetBulkRequest {
		p.MaxRepetitions = uint32(q.values)
	}
	if v.version == gosnmp.Version3 {
		sp := v.security()
		sp.AuthoritativeEngineBoots, sp.AuthoritativeEngineTime = v.engine.boots, v.engine.now()
		if v.level&gosnmp.AuthPriv == gosnmp.AuthPriv {
			// MarshalMsg sends what is here and draws none itself.
			sp.PrivacyParameters = make([]byte, 8)
			_, _ = rand.Read(sp.PrivacyParameters)
		}
		p.MsgFlags, p.SecurityModel, p.SecurityParameters = v.level|gosnmp.Reportable, gosnmp.UserSecurityModel, sp
		p.MsgID, p.MsgMaxSize = id, maxAnswer
		p.ContextEngineID, p.ContextName = v.engine.id, v.context
	}
	msg, err := p.MarshalMsg()
	return id, msg, err
}

// discovery is the question an SNMPv3 engine answers with who it is (RFC 3414, 4): it has no
// engine, no user and asks for nothing.
func discovery() (uint32, []byte, error) {
	id := newID()
	p := &gosnmp.SnmpPacket{Version: gosnmp.Version3, MsgFlags: gosnmp.Reportable, SecurityModel: gosnmp.UserSecurityModel,
		SecurityParameters: &gosnmp.UsmSecurityParameters{AuthenticationProtocol: gosnmp.NoAuth, PrivacyProtocol: gosnmp.NoPriv},
		PDUType:            gosnmp.GetRequest, MsgID: id, RequestID: id, MsgMaxSize: maxAnswer}
	msg, err := p.MarshalMsg()
	return id, msg, err
}

// open reads an answer: in SNMPv3 one that is not signed, or not encrypted, as the question
// was is refused, or anybody's would do.
func (v *voice) open(msg []byte) (p *gosnmp.SnmpPacket, err error) {
	// The message is the network's, and gosnmp has read past the end of one before.
	defer func() {
		if e := recover(); e != nil {
			p, err = nil, fmt.Errorf("an answer that cannot be read: %v", e)
		}
	}()
	g := &gosnmp.GoSNMP{Version: v.version}
	if v.version == gosnmp.Version3 {
		g.SecurityModel, g.MsgFlags, g.SecurityParameters = gosnmp.UserSecurityModel, v.level, v.security()
	}
	// It blanks the signature in place to work it out again.
	p, err = g.UnmarshalTrap(bytes.Clone(msg), false)
	if err == nil && p.PDUType != gosnmp.GetResponse && p.PDUType != gosnmp.Report {
		return nil, errors.New("an answer that is none")
	}
	return p, err
}
