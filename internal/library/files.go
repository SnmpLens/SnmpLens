package library

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"SnmpLens/pkg/imagegate"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/preset"
)

// What a file of a library is held to: what it holds is what its kind says, and its name is
// one every computer of the team can give it.

// MaxMIB is the largest MIB there is. The largest in circulation are a couple of megabytes.
const MaxMIB = 16 << 20

var mostOf = map[Kind]int64{MIBs: MaxMIB, Pictures: imagegate.MaxBytes, Presets: preset.MaxFileBytes}

// Sum is what a file is known by: the SHA-256 of what it holds.
func Sum(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Pack is a file compressed.
func Pack(raw []byte) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, _ = w.Write(raw) // a buffer takes everything
	_ = w.Close()
	return b.Bytes()
}

// Unpack is what a content holds, which is held to its sum.
func (c Content) Unpack(kind Kind) ([]byte, error) {
	raw, err := unpack(c.Body, mostOf[kind])
	if err == nil && Sum(raw) != c.Sum {
		err = errors.New("what came is not what was asked for")
	}
	return raw, err
}

func unpack(body []byte, most int64) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(r, most+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > most {
		return nil, fmt.Errorf("this file is over %d KB, which is the most one may be", most/1024)
	}
	return raw, nil
}

// Check says why a file is not one of its kind that a library takes: a window asks it of what
// its server gives.
func Check(kind Kind, raw []byte) error {
	_, err := gate(kind, raw)
	return err
}

// gate says why a file is not of its kind, and the module a MIB declares. It is no check of
// what is in it: a MIB with a mistake is what the editor is for, and a preset with one says
// so where it is listed. A MIB that no copy of SnmpLens would read is one that every window of
// the team would be given for nothing.
func gate(kind Kind, raw []byte) (module string, err error) {
	switch kind {
	case MIBs:
		if _, summary, hint, reject := mib.ClassifyImport(raw); reject {
			return "", errors.New(strings.TrimSuffix(summary+" — "+hint, " — "))
		}
		if err := mib.Unreadable(raw); err != nil {
			return "", err
		}
		content, _, _ := mib.DecodeSource(raw)
		return mib.ModuleName(content), nil
	case Pictures:
		_, err = imagegate.Inspect(raw)
	case Presets:
		err = preset.Declared(raw)
	}
	return "", err
}

// BadName is the code of a name GoodName refuses.
const BadName = "badFileName"

// GoodName says why a file may not have a name.
func GoodName(name string) error {
	bad := func(why string) error {
		return &refusal{BadName, fmt.Sprintf("%q cannot be the name of a file: %s", name, why)}
	}
	switch {
	case name == "" || !utf8.ValidString(name):
		return bad("it is no text")
	case len(name) > 120:
		return bad("it is too long")
	case strings.TrimSpace(name) != name || strings.HasPrefix(name, ".") || strings.HasSuffix(name, "."):
		return bad("it begins or ends with a dot or a space")
	case strings.ContainsFunc(name, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || strings.ContainsRune(`<>:"/\|?*`, r)
	}):
		return bad(`it has a character that some systems refuse, or that is not seen: < > : " / \ | ? *`)
	case reserved(name):
		return bad("Windows keeps it for itself")
	}
	return nil
}

// reserved are the names of the devices Windows has in every folder, whatever comes after a
// dot, spaces before it included.
func reserved(name string) bool {
	name, _, _ = strings.Cut(strings.ToUpper(name), ".")
	switch name = strings.TrimRight(name, " "); name {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	number, ok := strings.CutPrefix(name, "COM")
	if !ok {
		number, ok = strings.CutPrefix(name, "LPT")
	}
	return ok && utf8.RuneCountInString(number) == 1 && strings.Contains("0123456789¹²³", number)
}

// NameOf says why a file of a kind may not have a name: GoodName, and no computer is to open
// it as something else than what it is.
func NameOf(kind Kind, name string) error {
	if err := GoodName(name); err != nil {
		return err
	}
	ends := strings.ToLower(filepath.Ext(name))
	switch {
	case kind == Presets && ends != ".json":
		return &refusal{BadName, fmt.Sprintf("%q cannot be the name of a preset: it ends in .json", name)}
	case kind == Pictures && !slices.Contains([]string{".png", ".jpg", ".jpeg", ".gif"}, ends):
		return &refusal{BadName, fmt.Sprintf("%q cannot be the name of a picture: it ends in .png, .jpg or .gif", name)}
	case kind == MIBs && slices.Contains(run, ends):
		return &refusal{BadName, fmt.Sprintf("%q cannot be the name of a MIB: a computer would open it as something else", name)}
	}
	return nil
}

// run are the ends of the names of what a computer runs, or reads as it lists a folder.
var run = strings.Fields(`.app .application .appref-ms .bat .chm .cmd .com .command .cpl .desktop .dll .exe .gadget .hta .htm .html .inf .ini
	.jar .js .jse .library-ms .lnk .msc .msi .msp .pif .ps1 .py .reg .scf .scr .searchconnector-ms .settingcontent-ms .sh .svg .sys .theme .url
	.vb .vbe .vbs .webloc .wsf .wsh .xhtml .xml`)
