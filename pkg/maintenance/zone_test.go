package maintenance

import (
	"testing"
	"time"
)

func TestTheZoneOfThisComputerIsNamed(t *testing.T) {
	if name := LocalZone(); name == "" {
		if _, offset := time.Now().Zone(); offset%3600 == 0 {
			t.Error("it has no name")
		}
	} else if z, err := time.LoadLocation(name); err != nil || time.Now().In(z).Format("15:04") != time.Now().Format("15:04") {
		t.Errorf("%s is not the zone here: %v", name, err)
	}
	for _, name := range []string{"", "Local", "Europe/Nowhere"} {
		if likeHere(name) {
			t.Errorf("%q is a zone", name)
		}
	}
}
