package maintenance

import (
	"testing"
	"time"
)

func TestEveryZoneOfWindowsIsKnown(t *testing.T) {
	for windows, name := range ianaOf {
		if _, err := time.LoadLocation(name); err != nil {
			t.Errorf("%s is %s: %v", windows, name, err)
		}
	}
}
