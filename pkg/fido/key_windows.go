package fido

import (
	"context"
	"errors"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// On Windows no program opens a security key itself: the system asks for it, with its own
// window (webauthn.dll), and whatever it knows signs as well, Windows Hello and a telephone
// included. What it takes is described in Microsoft's webauthn.h, whose first fields are
// here: each structure says which version of it was filled in.

var (
	webauthn = windows.NewLazySystemDLL("webauthn.dll")
	user32   = windows.NewLazySystemDLL("user32.dll")

	apiVersion     = webauthn.NewProc("WebAuthNGetApiVersionNumber")
	makeCredential = webauthn.NewProc("WebAuthNAuthenticatorMakeCredential")
	getAssertion   = webauthn.NewProc("WebAuthNAuthenticatorGetAssertion")
	freeMade       = webauthn.NewProc("WebAuthNFreeCredentialAttestation")
	freeSigned     = webauthn.NewProc("WebAuthNFreeAssertion")
	cancellationID = webauthn.NewProc("WebAuthNGetCancellationId")
	cancelCurrent  = webauthn.NewProc("WebAuthNCancelCurrentOperation")

	foreground = user32.NewProc("GetForegroundWindow")
)

// Supported says that SnmpLens uses the security keys of this computer.
func Supported() bool {
	for _, p := range []*windows.LazyProc{apiVersion, makeCredential, getAssertion, freeMade, freeSigned, cancellationID, cancelCurrent} {
		if p.Find() != nil {
			return false
		}
	}
	n, _, _ := apiVersion.Call()
	return n >= 1
}

type winRP struct {
	version        uint32
	id, name, icon *uint16
}

type winUser struct {
	version             uint32
	idSize              uint32
	id                  *byte
	name, icon, display *uint16
}

type winClientData struct {
	version uint32
	size    uint32
	json    *byte
	hash    *uint16
}

type winWay struct {
	version uint32
	kind    *uint16
	alg     int32
}

type winWays struct {
	count uint32
	list  *winWay
}

type winCredential struct {
	version uint32
	idSize  uint32
	id      *byte
	kind    *uint16
}

type winCredentials struct {
	count uint32
	list  *winCredential
}

type winExtensions struct {
	count uint32
	list  unsafe.Pointer
}

// winMaking is version 2 of WEBAUTHN_AUTHENTICATOR_MAKE_CREDENTIAL_OPTIONS.
type winMaking struct {
	version      uint32
	milliseconds uint32
	not          winCredentials
	extensions   winExtensions
	attachment   uint32
	resident     int32
	verification uint32
	attestation  uint32
	flags        uint32
	cancellation *windows.GUID
}

// winSigning is version 3 of WEBAUTHN_AUTHENTICATOR_GET_ASSERTION_OPTIONS.
type winSigning struct {
	version      uint32
	milliseconds uint32
	known        winCredentials
	extensions   winExtensions
	attachment   uint32
	verification uint32
	flags        uint32
	oldApp       *uint16
	oldAppUsed   *int32
	cancellation *windows.GUID
}

// winMade and winSigned are the beginning of what comes back, which is all that is read.
type winMade struct {
	version  uint32
	format   *uint16
	dataSize uint32
	data     *byte
}

type winSigned struct {
	version       uint32
	dataSize      uint32
	data          *byte
	signatureSize uint32
	signature     *byte
	credential    winCredential
}

const (
	discouraged   = 3 // WEBAUTHN_USER_VERIFICATION_REQUIREMENT_DISCOURAGED
	noAttestation = 1 // WEBAUTHN_ATTESTATION_CONVEYANCE_PREFERENCE_NONE
)

func utf16(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(s) // which only a zero in it refuses, and there is none
	return p
}

func (r Request) clientData() *winClientData {
	return &winClientData{version: 1, size: uint32(len(r.ClientData)), json: &r.ClientData[0], hash: utf16("SHA-256")}
}

func (r Request) credentials() winCredentials {
	var list []winCredential
	for _, id := range r.Known {
		if len(id) > 0 {
			list = append(list, winCredential{version: 1, idSize: uint32(len(id)), id: &id[0], kind: utf16(publicKey)})
		}
	}
	return winCredentials{uint32(len(list)), unsafe.SliceData(list)}
}

// milliseconds is how long ctx leaves.
func milliseconds(ctx context.Context) uint32 {
	if end, ok := ctx.Deadline(); ok {
		return uint32(max(1000, min(time.Until(end), 10*time.Minute).Milliseconds()))
	}
	return 60_000
}

// calls runs one of the two, which holds its thread until somebody has answered the window
// of the system, and closes that window when it is given up.
func calls(ctx context.Context, do func(cancellation *windows.GUID) uintptr) error {
	if !Supported() {
		return ErrNotHere
	}
	var id windows.GUID
	if hr, _, _ := cancellationID.Call(uintptr(unsafe.Pointer(&id))); int32(hr) < 0 {
		return windows.Errno(hr)
	}
	end := context.AfterFunc(ctx, func() { _, _, _ = cancelCurrent.Call(uintptr(unsafe.Pointer(&id))) })
	hr := do(&id)
	if !end() && errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	}
	return wentHow(uint32(hr))
}

// What the system answers (HRESULT).
const (
	nteExists         = 0x8009000f
	nteNotFound       = 0x80090011
	nteNoDevice       = 0x80090035
	nteUserCancelled  = 0x80090036
	hresultCancelled  = 0x800704c7
	hresultTimeout    = 0x800705b4
	hresultNotSupport = 0x80070032
)

func wentHow(hr uint32) error {
	switch hr {
	case nteExists:
		return ErrAlready
	case nteNotFound:
		return ErrStranger
	case nteNoDevice:
		return ErrNone
	case nteUserCancelled, hresultCancelled, hresultTimeout:
		return ErrNotTouched
	case hresultNotSupport:
		return ErrNotHere
	}
	if int32(hr) < 0 {
		return windows.Errno(hr)
	}
	return nil
}

// Make has a key make one more of what it signs with, and waits for one to be plugged in and
// touched.
func Make(ctx context.Context, r Request) (Answer, error) {
	var a Answer
	user := &winUser{version: 1, idSize: uint32(len(r.User)), id: &r.User[0], name: utf16(r.Name), display: utf16(r.Name)}
	rp := &winRP{version: 1, id: utf16(RP), name: utf16("SnmpLens")}
	kind := utf16(publicKey)
	ways := []winWay{{1, kind, es256}, {1, kind, rs256}}
	all := &winWays{uint32(len(ways)), &ways[0]}
	data := r.clientData()
	err := calls(ctx, func(cancellation *windows.GUID) uintptr {
		how := &winMaking{version: 2, milliseconds: milliseconds(ctx), not: r.credentials(),
			verification: discouraged, attestation: noAttestation, cancellation: cancellation}
		window, _, _ := foreground.Call()
		var made *winMade
		hr, _, _ := makeCredential.Call(window, uintptr(unsafe.Pointer(rp)), uintptr(unsafe.Pointer(user)), uintptr(unsafe.Pointer(all)),
			uintptr(unsafe.Pointer(data)), uintptr(unsafe.Pointer(how)), uintptr(unsafe.Pointer(&made)))
		if made != nil {
			a.Data = copied(made.data, made.dataSize)
			_, _, _ = freeMade.Call(uintptr(unsafe.Pointer(made)))
		}
		runtime.KeepAlive(how)
		return hr
	})
	runtime.KeepAlive([]any{user, rp, ways, all, data, r})
	return a, err
}

// Sign has a key that was made sign.
func Sign(ctx context.Context, r Request) (Answer, error) {
	var a Answer
	rp, data := utf16(RP), r.clientData()
	err := calls(ctx, func(cancellation *windows.GUID) uintptr {
		how := &winSigning{version: 3, milliseconds: milliseconds(ctx), known: r.credentials(), verification: discouraged, cancellation: cancellation}
		window, _, _ := foreground.Call()
		var signed *winSigned
		hr, _, _ := getAssertion.Call(window, uintptr(unsafe.Pointer(rp)), uintptr(unsafe.Pointer(data)),
			uintptr(unsafe.Pointer(how)), uintptr(unsafe.Pointer(&signed)))
		if signed != nil {
			a = Answer{ID: copied(signed.credential.id, signed.credential.idSize), Data: copied(signed.data, signed.dataSize), Signature: copied(signed.signature, signed.signatureSize)}
			_, _, _ = freeSigned.Call(uintptr(unsafe.Pointer(signed)))
		}
		runtime.KeepAlive(how)
		return hr
	})
	runtime.KeepAlive([]any{rp, data, r})
	return a, err
}

func copied(p *byte, n uint32) []byte {
	if p == nil {
		return nil
	}
	return append([]byte(nil), unsafe.Slice(p, n)...)
}
