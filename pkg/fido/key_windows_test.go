package fido

import (
	"testing"
	"unsafe"
)

// Where each field is, as a C compiler has it from Microsoft's webauthn.h: one that moved
// would have the system read a pointer out of something else.
func TestWhatWindowsIsGivenIsLaidOutAsItReadsIt(t *testing.T) {
	var (
		rp     winRP
		user   winUser
		data   winClientData
		way    winWay
		one    winCredential
		making winMaking
		sign   winSigning
		made   winMade
		signed winSigned
	)
	for name, is := range map[string][2]uintptr{
		"rp":                  {unsafe.Sizeof(rp), 32},
		"rp.name":             {unsafe.Offsetof(rp.name), 16},
		"user":                {unsafe.Sizeof(user), 40},
		"user.id":             {unsafe.Offsetof(user.id), 8},
		"user.display":        {unsafe.Offsetof(user.display), 32},
		"data":                {unsafe.Sizeof(data), 24},
		"data.hash":           {unsafe.Offsetof(data.hash), 16},
		"way":                 {unsafe.Sizeof(way), 24},
		"way.alg":             {unsafe.Offsetof(way.alg), 16},
		"ways":                {unsafe.Sizeof(winWays{}), 16},
		"credential":          {unsafe.Sizeof(one), 24},
		"credential.kind":     {unsafe.Offsetof(one.kind), 16},
		"credentials":         {unsafe.Sizeof(winCredentials{}), 16},
		"extensions":          {unsafe.Sizeof(winExtensions{}), 16},
		"making.not":          {unsafe.Offsetof(making.not), 8},
		"making.extensions":   {unsafe.Offsetof(making.extensions), 24},
		"making.attachment":   {unsafe.Offsetof(making.attachment), 40},
		"making.resident":     {unsafe.Offsetof(making.resident), 44},
		"making.verification": {unsafe.Offsetof(making.verification), 48},
		"making.attestation":  {unsafe.Offsetof(making.attestation), 52},
		"making.flags":        {unsafe.Offsetof(making.flags), 56},
		"making.cancellation": {unsafe.Offsetof(making.cancellation), 64},
		"sign.known":          {unsafe.Offsetof(sign.known), 8},
		"sign.extensions":     {unsafe.Offsetof(sign.extensions), 24},
		"sign.attachment":     {unsafe.Offsetof(sign.attachment), 40},
		"sign.verification":   {unsafe.Offsetof(sign.verification), 44},
		"sign.flags":          {unsafe.Offsetof(sign.flags), 48},
		"sign.oldApp":         {unsafe.Offsetof(sign.oldApp), 56},
		"sign.oldAppUsed":     {unsafe.Offsetof(sign.oldAppUsed), 64},
		"sign.cancellation":   {unsafe.Offsetof(sign.cancellation), 72},
		"made.dataSize":       {unsafe.Offsetof(made.dataSize), 16},
		"made.data":           {unsafe.Offsetof(made.data), 24},
		"signed.dataSize":     {unsafe.Offsetof(signed.dataSize), 4},
		"signed.data":         {unsafe.Offsetof(signed.data), 8},
		"signed.size":         {unsafe.Offsetof(signed.signatureSize), 16},
		"signed.signature":    {unsafe.Offsetof(signed.signature), 24},
		"signed.credential":   {unsafe.Offsetof(signed.credential), 32},
	} {
		if is[0] != is[1] {
			t.Errorf("%s: %d, and the system reads it at %d", name, is[0], is[1])
		}
	}
}

// The library is Windows' own, and has all that is asked of it.
func TestWindowsHasSecurityKeys(t *testing.T) {
	if !Supported() {
		t.Skip("this Windows has none")
	}
}
