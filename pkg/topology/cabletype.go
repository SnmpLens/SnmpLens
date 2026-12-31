package topology

import (
	"regexp"
	"strings"

	"SnmpLens/pkg/layers"
)

// What a cable is said to be by whoever laid it, which no port says: SNMP tells a fibre
// from a pair of wires, and at most what the module at its end is made for.

// CableFamily is the types cables are most often of, by what they are made of: Medium is ""
// for those that are of either. A type is only words, and whoever has another writes it.
type CableFamily struct {
	ID     string
	Medium layers.Medium
	Types  []string
}

const (
	SingleMode  = "singleMode"
	Multimode   = "multimode"
	TwistedPair = "twistedPair"
	// Direct is a cable that comes with its two modules.
	Direct = "direct"
)

var CableFamilies = []CableFamily{
	{SingleMode, layers.Fibre, []string{"OS1a", "OS2"}},
	{Multimode, layers.Fibre, []string{"OM1", "OM2", "OM3", "OM4", "OM5"}},
	{TwistedPair, layers.Copper, []string{"Cat 5e", "Cat 6", "Cat 6A", "Cat 7", "Cat 7A", "Cat 8"}},
	{Direct, "", []string{"DAC", "AOC"}},
}

// CableType is a type as it is written here, and its family: "cat6a" is Cat 6A. One that is
// of none is given back as it is, with no family.
func CableType(written string) (string, *CableFamily) {
	key := typeKey(written)
	for i := range CableFamilies {
		for _, t := range CableFamilies[i].Types {
			if key != "" && typeKey(t) == key {
				return t, &CableFamilies[i]
			}
		}
	}
	return written, nil
}

var typeWord = regexp.MustCompile(`^CATEGORY|[^A-Z0-9]+`)

func typeKey(s string) string {
	return typeWord.ReplaceAllStringFunc(strings.ToUpper(strings.TrimSpace(s)), func(m string) string {
		if m == "CATEGORY" {
			return "CAT"
		}
		return ""
	})
}

// Mismatch is what a port has against the type a cable is said to be of.
type Mismatch struct {
	// Medium is what the ports say it is made of, when that is not it.
	Medium layers.Medium
	// Module is what is in a port, or what the port is, that is made for fibre of
	// another Family.
	Module, Family string
}

// Against is what the ports of a cable have against a type, nil when they have nothing.
func (c *Cable) Against(written string) *Mismatch {
	_, of := CableType(written)
	if c == nil || of == nil || of.Medium == "" {
		return nil
	}
	if c.Medium != "" && c.Medium != of.Medium {
		return &Mismatch{Medium: c.Medium}
	}
	for _, p := range []*layers.Port{c.AtA, c.AtB} {
		if p == nil || of.Medium != layers.Fibre {
			continue
		}
		for _, said := range []string{p.Type, p.Module} {
			if family := fibreFor(said); family != "" && family != of.ID {
				return &Mismatch{Module: said, Family: family}
			}
		}
	}
	return nil
}

var opticWord = regexp.MustCompile(`[^A-Z0-9]+|BASE`)

// fibreFor is the family of fibre a port or a module is made for, by its name: "" for one
// that does not say, and for 1000BASE-LX and the like, which go through both.
func fibreFor(said string) string {
	for _, w := range opticWord.Split(strings.ToUpper(said), -1) {
		switch w {
		case "SX", "SR", "SR2", "SR4", "SR8", "SR10", "SW", "LRM":
			return Multimode
		case "LR", "LR4", "LR8", "ER", "ER4", "ZR", "LX10", "EX", "ZX", "FR", "FR4", "DR", "DR4", "LW", "EW", "BX10D", "BX10U":
			return SingleMode
		}
	}
	return ""
}
