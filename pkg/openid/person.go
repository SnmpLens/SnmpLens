package openid

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

// Person is somebody a provider has just answered for.
type Person struct {
	// ID is what it never changes of them, for this application.
	ID string `json:"id"`
	// Name is what they are called here, and Called what people call them.
	Name   string `json:"name"`
	Called string `json:"called,omitempty"`
	// Claims are what it says of them.
	Claims map[string]any `json:"-"`
	// Renews is what their sign-in is renewed by, "" for nothing.
	Renews string `json:"-"`
	// Asked is when it asked them who they are, zero when it does not say.
	Asked time.Time `json:"-"`
}

// person is who the claims are of, with those of them that this server is after.
func (c Config) person(claims map[string]any) *Person {
	p := &Person{Claims: claims}
	p.ID, _ = claims["sub"].(string)
	p.Called = strings.TrimSpace(first(claims, "name"))
	if c.Login != "" {
		p.Name = first(claims, c.Login)
	} else if p.Name = first(claims, "preferred_username"); p.Name == "" && p.Holds("email", first(claims, "email")) {
		p.Name = first(claims, "email")
	}
	p.Name = strings.ToLower(norm.NFC.String(strings.TrimSpace(p.Name)))
	return p
}

func first(claims map[string]any, name string) string {
	if list := texts(at(claims, name)); len(list) > 0 {
		return list[0]
	}
	return ""
}

// at is the claim of a name, or one that is in others: realm_access.roles.
func at(claims map[string]any, path string) any {
	if v, ok := claims[path]; ok {
		return v
	}
	for i, r := range path {
		if r != '.' {
			continue
		}
		if in, ok := claims[path[:i]].(map[string]any); ok {
			if v := at(in, path[i+1:]); v != nil {
				return v
			}
		}
	}
	return nil
}

// texts are the values a claim has.
func texts(v any) (list []string) {
	switch v := v.(type) {
	case string:
		return []string{v}
	case bool, json.Number:
		return []string{fmt.Sprint(v)}
	case []any:
		for _, x := range v {
			if _, more := x.([]any); !more {
				list = append(list, texts(x)...)
			}
		}
	}
	return list
}

// Holds says that a claim of theirs has this value. An address the provider does not say it
// checked is what somebody wrote, and holds nothing.
func (p *Person) Holds(claim, value string) bool {
	if value == "" {
		return false
	}
	if claim == "email" && first(p.Claims, "email_verified") != "true" {
		return false
	}
	return slices.ContainsFunc(texts(at(p.Claims, claim)), func(s string) bool { return same(claim, s, value) })
}

func same(claim, is, value string) bool {
	return is == value || (claim == "email" || claim == "hd") && strings.EqualFold(is, value)
}

// Holds is the same, of what a provider said of somebody.
func Holds(said []Said, claim, value string) bool {
	return slices.ContainsFunc(said, func(s Said) bool { return s.Gives && s.Claim == claim && same(claim, s.Value, value) })
}

// Overflows says that they have more values of a claim than the provider writes down, as Entra
// ID does of more than two hundred groups: it says where to ask for them instead.
func (p *Person) Overflows(claim string) bool {
	if names, ok := p.Claims["_claim_names"].(map[string]any); ok && names[claim] != nil {
		return true
	}
	return claim == "groups" && first(p.Claims, "hasgroups") == "true"
}

// people write these themselves, or a provider changes them as it likes, or they are of the
// answer and not of the person: none says what somebody may do.
var saysNothing = []string{
	"name", "given_name", "family_name", "middle_name", "nickname", "preferred_username", "unique_name", "upn", "profile", "picture", "website", "gender",
	"birthdate", "zoneinfo", "locale", "phone_number", "phone_number_verified", "address", "updated_at", "email_verified",
	"iss", "aud", "exp", "iat", "nbf", "nonce", "auth_time", "azp", "jti", "sid", "at_hash", "c_hash", "s_hash", "typ", "acr", "amr", "session_state", "uti", "rh", "ver", "aio",
	"hasgroups",
}

// Gives says that a claim may say what somebody may do.
func Gives(claim string) bool {
	top, _, _ := strings.Cut(claim, ".")
	return claim != "" && len(claim) <= maxText && !slices.Contains(saysNothing, claim) && !slices.Contains(saysNothing, top) && !strings.HasPrefix(claim, "_")
}

// Said is one thing a provider says of somebody.
type Said struct {
	Claim string `json:"claim"`
	Value string `json:"value"`
	// Gives says that it may say what they may do.
	Gives bool `json:"gives,omitempty"`
}

// maxSaid is how much of it is shown.
const maxSaid = 300

// Says are what a person is told that the provider says of them: what may give something first.
func (p *Person) Says() (list []Said) {
	var add func(claims map[string]any, before string, deep int)
	add = func(claims map[string]any, before string, deep int) {
		for _, name := range slices.Sorted(maps.Keys(claims)) {
			if in, ok := claims[name].(map[string]any); ok && deep < 4 {
				add(in, before+name+".", deep+1)
				continue
			}
			for _, v := range texts(claims[name]) {
				if len(list) == maxSaid {
					return
				}
				is := Said{Claim: before + name, Value: v}
				is.Gives = len(v) <= maxText && Gives(is.Claim) && p.Holds(is.Claim, v)
				if r := []rune(v); len(r) > maxText {
					is.Value = string(r[:maxText]) + "…"
				}
				list = append(list, is)
			}
		}
	}
	add(p.Claims, "", 0)
	slices.SortStableFunc(list, func(a, b Said) int {
		if a.Gives == b.Gives {
			return 0
		} else if a.Gives {
			return -1
		}
		return 1
	})
	return list
}
