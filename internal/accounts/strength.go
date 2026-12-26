package accounts

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// What a password is held to: that it is long, and that it is none anybody would think of. It
// is never told which signs to hold: that makes people write "Password1!", and length does
// more (NIST SP 800-63B-4, 3.1.1.2). The window that asks for one and the server that takes
// it look at it by the same code.

// WeakError is a password that cannot be one.
type WeakError struct {
	Code string
	// Least is how many characters it has at least, for one that is too short.
	Least int
}

// Why a password cannot be one, by the code a window says it by.
const (
	TooShort = "passwordShort"
	TooLong  = "passwordLong"
	TooEasy  = "passwordEasy"
	WasUsed  = "passwordUsed"
)

func (e *WeakError) ErrorCode() string { return e.Code }

func (e *WeakError) Error() string {
	switch e.Code {
	case TooShort:
		return fmt.Sprintf("a password has at least %d characters", e.Least)
	case TooLong:
		return fmt.Sprintf("a password has at most %d characters", maxPassword)
	case WasUsed:
		return "this password was used already, not long ago"
	}
	return "this password is easy to guess: it is made of common words, of rows of keys, of the same signs again or of the account's name"
}

const (
	// MinPassword is the shortest an administrator may allow, and maxPassword the longest
	// there is, which is there for what works it out.
	MinPassword = 12
	maxPassword = 256
	// leastTold is how many things there are to guess in one at least (told).
	leastTold = 8
	// ShortestWord and LongestWord are what is looked for among the common ones.
	ShortestWord, LongestWord = 4, 24
)

// normal is a password as it is worked out: the same signs typed on another system may be
// other characters (NFC).
func normal(password string) string { return norm.NFC.String(password) }

// CheckPassword says why a password is not one for the account of this name.
func (r Rules) CheckPassword(password, name string) error {
	password = normal(password)
	switch {
	case len([]rune(password)) < r.Length:
		return &WeakError{Code: TooShort, Least: r.Length}
	case len(password) > maxPassword:
		return &WeakError{Code: TooLong}
	case told(password, name) < leastTold:
		return &WeakError{Code: TooEasy}
	}
	return nil
}

// told is how many things somebody has to guess to have a password, at the least: a common
// word is two of them however long it is, a year or a sign is one, and what goes on by itself
// none or nearly: the same sign again, the next letter, digit or key, what was written before.
func told(password, name string) (n int) {
	s := []rune(strings.ToLower(password))
	name = strings.ToLower(name)
	for i := 0; i < len(s); {
		if of := given(s[i:], name); of > 0 {
			i += of
			continue
		}
		if of := again(s, i); of >= 3 {
			n, i = n+1, i+of
			continue
		}
		if year(s[i:]) {
			n, i = n+1, i+4
			continue
		}
		if of := word(s[i:]); of > 0 {
			n, i = n+2, i+of
			continue
		}
		if i == 0 || !follows(s[i-1], s[i]) {
			n++
		}
		i++
	}
	return n
}

// given is how long what everybody knows is at the beginning of s: whose password it is, and
// what it is for.
func given(s []rune, name string) int {
	for _, w := range []string{name, "snmplens"} {
		if w := []rune(w); len(w) >= 3 && len(s) >= len(w) && slices.Equal(s[:len(w)], w) {
			return len(w)
		}
	}
	return 0
}

// again is how much of what is at i was written before.
func again(s []rune, i int) (most int) {
	for from := range i {
		n := 0
		for i+n < len(s) && s[from+n] == s[i+n] {
			n++
		}
		most = max(most, n)
	}
	return most
}

// rows are what is under the fingers of those who type without thinking: of the keyboards of
// the five languages SnmpLens speaks.
var rows = []string{"qwertyuiop", "asdfghjkl", "zxcvbnm", "azertyuiop", "qsdfghjklm", "wxcvbn", "qwertzuiop", "yxcvbnm", "1234567890"}

func follows(a, b rune) bool {
	if a == b || (a-b == 1 || b-a == 1) && (unicode.IsDigit(a) && unicode.IsDigit(b) || unicode.IsLetter(a) && unicode.IsLetter(b)) {
		return true
	}
	for _, row := range rows {
		if i, j := strings.IndexRune(row, a), strings.IndexRune(row, b); i >= 0 && j >= 0 && (i-j == 1 || j-i == 1) {
			return true
		}
	}
	return false
}

// year says that s begins with one of ours.
func year(s []rune) bool {
	if len(s) < 4 {
		return false
	}
	y := string(s[:4])
	return (y[:2] == "19" || y[:2] == "20") && strings.Trim(y, "0123456789") == ""
}

// word is how long the longest common word at the beginning of s is, letters written as digits
// or signs included.
func word(s []rune) int {
	for n := min(len(s), LongestWord); n >= ShortestWord; n-- {
		w := string(s[:n])
		if common(w) || strings.ContainsAny(w, "0134578@$!") && (common(asL.Replace(w)) || common(asI.Replace(w))) {
			return n
		}
	}
	return 0
}

var (
	asL = strings.NewReplacer("0", "o", "1", "l", "3", "e", "4", "a", "5", "s", "7", "t", "8", "b", "@", "a", "$", "s", "!", "l")
	asI = strings.NewReplacer("0", "o", "1", "i", "3", "e", "4", "a", "5", "s", "7", "t", "8", "b", "@", "a", "$", "s", "!", "i")
)

// commonWords are the beginnings of the SHA-256 of each, one after the other and in order
// (tools/commonwords, which says where they are from).
//
//go:embed common.bin
var commonWords []byte

// wordSize is how much is kept of each: one in a billion of the others is taken for one.
const wordSize = 5

func common(w string) bool {
	sum := sha256.Sum256([]byte(w))
	low, high := 0, len(commonWords)/wordSize
	for low < high {
		mid := (low + high) / 2
		switch bytes.Compare(commonWords[mid*wordSize:(mid+1)*wordSize], sum[:wordSize]) {
		case 0:
			return true
		case -1:
			low = mid + 1
		default:
			high = mid
		}
	}
	return false
}

// PackWords is how common words are kept.
func PackWords(words []string) []byte {
	sums := make([][]byte, 0, len(words))
	for _, w := range words {
		sum := sha256.Sum256([]byte(w))
		sums = append(sums, sum[:wordSize])
	}
	slices.SortFunc(sums, bytes.Compare)
	return bytes.Join(slices.CompactFunc(sums, bytes.Equal), nil)
}
