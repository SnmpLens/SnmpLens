package fido_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"

	"SnmpLens/pkg/fido"
	"SnmpLens/pkg/fido/fidotest"
)

var certificate = []byte("the certificate of the server")

func request(doing, question string, known ...[]byte) fido.Request {
	return fido.Request{ClientData: fido.ClientData(doing, []byte(question), certificate), Known: known, User: []byte("somebody"), Name: "ana"}
}

func within(t *testing.T) context.Context {
	ctx, end := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(end)
	return ctx
}

// A key is made, and signs, whichever words it speaks and whatever it is set to.
func TestAKeyIsMadeAndSigns(t *testing.T) {
	for name, k := range map[string]*fidotest.Key{
		"of now and of before": {},
		"of now alone":         {New: true},
		"of before alone":      {Old: true},
		"with a PIN":           {PIN: true},
		"with a PIN, of 2.1":   {PIN: true, Lax: true, New: true},
		"that others ask":      {Others: true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := within(t)
			a, err := fido.MakeOn(ctx, request(fido.Making, "one"), k.Plugged())
			if err != nil {
				t.Fatal(err)
			}
			key, err := fido.Made(a)
			if err != nil {
				t.Fatalf("%v, %x", err, a.Data)
			}
			// Among others that are not its own.
			ask := request(fido.Signing, "two", bytes.Repeat([]byte{1}, 64), key.ID)
			if a, err = fido.SignOn(ctx, ask, k.Plugged()); err != nil {
				t.Fatal(err)
			}
			count, err := key.Signed(ask.ClientData, a)
			if err != nil || count != 1 || !bytes.Equal(a.ID, key.ID) {
				t.Errorf("%d, %v, %x", count, err, a.ID)
			}
			// It is not made twice, and one that is not known does not sign.
			if _, err := fido.MakeOn(ctx, request(fido.Making, "three", key.ID), k.Plugged()); !errors.Is(err, fido.ErrAlready) {
				t.Errorf("made again: %v", err)
			}
			if _, err := fido.SignOn(ctx, request(fido.Signing, "four", bytes.Repeat([]byte{1}, 64)), k.Plugged()); !errors.Is(err, fido.ErrStranger) {
				t.Errorf("one that is not theirs: %v", err)
			}
		})
	}
}

// What one signs is good for that question, under that certificate, and once.
func TestWhatIsSignedIsForThisServerAndThisOnce(t *testing.T) {
	var k fidotest.Key
	key, err := fido.Made(k.Make(request(fido.Making, "one")))
	if err != nil {
		t.Fatal(err)
	}
	ask := request(fido.Signing, "two", key.ID)
	twin := k.Copy()
	a, err := k.Sign(ask)
	if err != nil {
		t.Fatal(err)
	}
	if key.Count, err = key.Signed(ask.ClientData, a); err != nil || key.Count != 1 {
		t.Fatalf("%d, %v", key.Count, err)
	}
	for why, data := range map[string][]byte{
		"another question":    fido.ClientData(fido.Signing, []byte("three"), certificate),
		"another certificate": fido.ClientData(fido.Signing, []byte("two"), []byte("of somebody in between")),
		"another purpose":     fido.ClientData(fido.Making, []byte("two"), certificate),
	} {
		fresh := key
		fresh.Count = 0
		if _, err := fresh.Signed(data, a); !errors.Is(err, fido.ErrWrong) {
			t.Errorf("%s: %v", why, err)
		}
	}
	if _, err := key.Signed(ask.ClientData, a); !errors.Is(err, fido.ErrWrong) {
		t.Errorf("the same twice: %v", err)
	}
	b, _ := twin.Sign(ask)
	if _, err := key.Signed(ask.ClientData, b); !errors.Is(err, fido.ErrWrong) {
		t.Errorf("a copy, which is behind: %v", err)
	}
	a, _ = k.Sign(ask)
	a.Data[32] = 0 // nobody touched it
	if _, err := key.Signed(ask.ClientData, a); !errors.Is(err, fido.ErrWrong) {
		t.Errorf("one nobody touched: %v", err)
	}
	var other fidotest.Key
	stranger, _ := fido.Made(other.Make(request(fido.Making, "one")))
	theirs, _ := other.Sign(request(fido.Signing, "two", stranger.ID))
	if _, err := key.Signed(ask.ClientData, theirs); !errors.Is(err, fido.ErrWrong) {
		t.Errorf("another key's: %v", err)
	}
}

// The one that is touched answers, and the others stop waiting.
func TestOneOfSeveralIsTouched(t *testing.T) {
	left, taken := &fidotest.Key{Left: true}, &fidotest.Key{}
	a, err := fido.MakeOn(within(t), request(fido.Making, "one"), left.Plugged(), taken.Plugged())
	if err != nil || len(a.Data) == 0 {
		t.Fatal(err)
	}
	// One that is theirs, beside one that is not.
	key, _ := fido.Made(a)
	var stranger fidotest.Key
	if a, err = fido.SignOn(within(t), request(fido.Signing, "two", key.ID), stranger.Plugged(), taken.Plugged()); err != nil || len(a.Signature) == 0 {
		t.Fatal(err)
	}
}

func TestAKeyNobodyTouches(t *testing.T) {
	for name, k := range map[string]*fidotest.Key{"now": {Left: true}, "before": {Left: true, Old: true}} {
		ctx, give := context.WithCancel(within(t))
		done := make(chan error, 1)
		plugged := k.Plugged()
		go func() {
			_, err := fido.MakeOn(ctx, request(fido.Making, "one"), plugged)
			done <- err
		}()
		time.Sleep(150 * time.Millisecond)
		give()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("%s: %v", name, err)
			}
		case <-time.After(time.Second):
			t.Errorf("%s: given up, it is still waited for", name)
		}
	}
}

// One that does nothing without its PIN says so.
func TestAKeyThatWantsItsPIN(t *testing.T) {
	k := &fidotest.Key{PIN: true, New: true}
	if _, err := fido.MakeOn(within(t), request(fido.Making, "one"), k.Plugged()); !errors.Is(err, fido.ErrWantsPIN) {
		t.Error(err)
	}
}

// One that goes away while it is asked is an error, and no wait.
func TestAKeyThatIsPulledOut(t *testing.T) {
	host, device := net.Pipe()
	go func() {
		_, _ = device.Read(make([]byte, 65))
		device.Close()
	}()
	if _, err := fido.MakeOn(within(t), request(fido.Making, "one"), host); err == nil {
		t.Error("it is made all the same")
	}
}

// What Windows does with the chip of some computers.
func TestWhatAChipSigns(t *testing.T) {
	on, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	public, _ := cbor.Marshal(map[int]any{1: 3, 3: -257, -1: on.N.Bytes(), -2: []byte{1, 0, 1}})
	app := sha256.Sum256([]byte(fido.RP))
	data := append(app[:], 1, 0, 0, 0, 0)
	ask := request(fido.Signing, "one")
	digest := sha256.Sum256(ask.ClientData)
	sum := sha256.Sum256(append(bytes.Clone(data), digest[:]...))
	signature, err := rsa.SignPKCS1v15(rand.Reader, on, 5, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	k := fido.Key{Public: public}
	for range 2 { // it does not count, and is good each time it is asked something else
		if n, err := k.Signed(ask.ClientData, fido.Answer{Data: data, Signature: signature}); err != nil || n != 0 {
			t.Errorf("%d, %v", n, err)
		}
	}
	signature[0] ^= 1
	if _, err := k.Signed(ask.ClientData, fido.Answer{Data: data, Signature: signature}); !errors.Is(err, fido.ErrWrong) {
		t.Error(err)
	}
}

// The examples of WebAuthn itself (Level 3, 16, Test Vectors), which are of another site than
// SnmpLens: what they made is read, and what it signed is its own.
func TestTheExamplesOfTheStandard(t *testing.T) {
	raw, err := os.ReadFile("testdata/webauthn-3.json")
	if err != nil {
		t.Fatal(err)
	}
	var examples map[string]struct{ AttestationObject, AuthenticatorData, ClientDataJSON, Signature string }
	if err := json.Unmarshal(raw, &examples); err != nil || len(examples) != 3 {
		t.Fatalf("%d, %v", len(examples), err)
	}
	of := func(s string) []byte {
		b, err := hex.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for name, e := range examples {
		var made struct {
			Data []byte `cbor:"authData"`
		}
		if err := cbor.Unmarshal(of(e.AttestationObject), &made); err != nil {
			t.Fatal(err)
		}
		app := sha256.Sum256([]byte(fido.RP))
		copy(made.Data, app[:])
		k, err := fido.Made(fido.Answer{Data: made.Data})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		data, client, signature := of(e.AuthenticatorData), of(e.ClientDataJSON), of(e.Signature)
		if !fido.Signs(k.Public, data, client, signature) {
			t.Errorf("%s: its signature is not taken", name)
		}
		client[0] ^= 1
		if fido.Signs(k.Public, data, client, signature) {
			t.Errorf("%s: it is taken for anything", name)
		}
	}
}

func TestKeysThatAreNone(t *testing.T) {
	encoded := func(v any) []byte { b, _ := cbor.Marshal(v); return b }
	for why, public := range map[string][]byte{
		"nothing":            nil,
		"no point":           encoded(map[int]any{1: 2, 3: -7, -1: 1, -2: make([]byte, 32), -3: make([]byte, 32)}),
		"another curve":      encoded(map[int]any{1: 2, 3: -7, -1: 2, -2: make([]byte, 32), -3: make([]byte, 32)}),
		"a short one":        encoded(map[int]any{1: 3, 3: -257, -1: make([]byte, 64), -2: []byte{1, 0, 1}}),
		"a way nobody asked": encoded(map[int]any{1: 1, 3: -8, -1: 6, -2: make([]byte, 32)}),
	} {
		if !fido.IsWrong(t, public) {
			t.Errorf("%s is taken for a key", why)
		}
	}
}

// Whatever the other side of the network sends for a key, or for what it signed, is read or
// refused.
func FuzzMade(f *testing.F) {
	var k fidotest.Key
	a := k.Make(request(fido.Making, "one"))
	f.Add(a.Data)
	f.Add(a.Data[:60])
	f.Fuzz(func(t *testing.T, data []byte) {
		if key, err := fido.Made(fido.Answer{Data: data}); err == nil {
			if len(key.ID) == 0 || len(key.Public) == 0 {
				t.Fatalf("%+v", key)
			}
			_, _ = key.Signed([]byte("x"), fido.Answer{Data: data, Signature: data})
		}
	})
}
