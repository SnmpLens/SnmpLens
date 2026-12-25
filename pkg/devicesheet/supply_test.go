package devicesheet

import "testing"

func TestAUPSAsItsMIBsSayIt(t *testing.T) {
	normal := map[string]any{upsBattery: 2, upsSeconds: 0, upsMinutes: 40, upsCharge: 100, upsSource: 3, upsAlarms: 0, apcBattery: 2, apcReplace: 1, apcOutput: 2}
	read := func(with map[string]any) *Supply {
		of := map[string]any{}
		for _, m := range []map[string]any{normal, with} {
			for k, v := range m {
				of[k] = v
			}
		}
		return Read(Power, Answer{Objects: objects(of)}).Power
	}
	if s := read(nil); s == nil || s.OnBattery || s.Low || s.Replace || s.Bypassed || s.Off || s.Alarms != 0 || *s.Charge != 100 || *s.Minutes != 40 {
		t.Errorf("as it should be: %+v", s)
	}
	for what, c := range map[string]struct {
		with map[string]any
		ok   func(*Supply) bool
	}{
		"on battery":          {map[string]any{upsSource: 5, upsSeconds: 90}, func(s *Supply) bool { return s.OnBattery && s.Seconds == 90 }},
		"on battery, for APC": {map[string]any{apcOutput: 3}, func(s *Supply) bool { return s.OnBattery }},
		"low":                 {map[string]any{upsBattery: 3}, func(s *Supply) bool { return s.Low && !s.OnBattery }},
		"to be replaced":      {map[string]any{apcReplace: 2}, func(s *Supply) bool { return s.Replace }},
		"bypassed":            {map[string]any{upsSource: 4}, func(s *Supply) bool { return s.Bypassed }},
		"off":                 {map[string]any{upsSource: 2}, func(s *Supply) bool { return s.Off }},
		"alarms":              {map[string]any{upsAlarms: 2}, func(s *Supply) bool { return s.Alarms == 2 }},
	} {
		if s := read(c.with); !c.ok(s) {
			t.Errorf("%s: %+v", what, s)
		}
	}
	if s := Read(Power, Answer{}).Power; s != nil {
		t.Errorf("a device that is none: %+v", s)
	}
	if len(Asks(Power).Objects) != 10 {
		t.Error("it is asked something else")
	}
}
