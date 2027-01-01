package guide

import (
	"strings"
	"testing"
)

// What somebody asks, in the words they have and in the five languages of the window, and
// the page that answers it, among the first three.
func TestAQuestionFindsItsAnswer(t *testing.T) {
	asked := [][2]string{
		{"my traps do not arrive", "snmp-traps-not-received.html"},
		{"mes traps n'arrivent pas", "snmp-traps-not-received.html"},
		{"无法接收陷阱", "snmp-traps-not-received.html"},
		{"Benachrichtigung E-Mail", "snmp-alerting.html"},
		{"trop de mails", "snmp-alerting.html#pace"},
		{"copia de seguridad", "settings-and-files.html#backup"},
		{"sauvegarde", "settings-and-files.html#backup"},
		{"raccourcis clavier", "settings-and-files.html#shortcuts"},
		{"where are my files", "settings-and-files.html#config"},
		{"let the agent propose a change", "ai-agent.html#proposals"},
		{"proposition de l'assistant", "ai-agent.html#proposals"},
		{"Vorschlag des Assistenten", "ai-agent.html#proposals"},
		{"dark mode", "settings-and-files.html#general"},
		{"alert when a time server is down", "network-tools.html#clocks"},
		{"surveiller mon serveur de temps", "network-tools.html#clocks"},
		{"open a ticket for an alert", "snmp-alerting.html#incidents"},
		{"créer un incident", "snmp-alerting.html#incidents"},
		{"mute alerts during planned work", "snmp-alerting.html#maintenances"},
		{"mettre un switch en maintenance", "snmp-alerting.html#maintenances"},
		{"Wartungsfenster planen", "snmp-alerting.html#maintenances"},
		{"Vorfall zuweisen", "snmp-alerting.html#incidents"},
		{"SnmpLens uses too much memory", "settings-and-files.html#diagnostic"},
		{"mon ordinateur est lent", "settings-and-files.html#diagnostic"},
		{"Prozessor Auslastung", "settings-and-files.html#diagnostic"},
		{"uptime report of the month", "snmp-monitoring.html#availability"},
		{"taux de disponibilité", "snmp-monitoring.html#availability"},
		{"Verfügbarkeit der Geräte", "snmp-monitoring.html#availability"},
		{"write the ID of a cable", "network-discovery.html#map-cables"},
		{"identifiant du câble", "network-discovery.html#map-cables"},
		{"Kabeltyp OM4", "network-discovery.html#map-cables"},
		{"scan my network every night", "network-discovery.html#repeated"},
		{"asset number of a device", "targets-and-credentials.html#targets-window"},
		{"numéro d'inventaire", "targets-and-credentials.html#targets-window"},
		{"draw a planned network", "network-discovery.html#network-plan"},
		{"dessiner un réseau prévu", "network-discovery.html#network-plan"},
		{"Netzwerk planen", "network-discovery.html#network-plan"},
		{"scheduled discovery", "network-discovery.html#repeated"},
		{"découverte planifiée", "network-discovery.html#repeated"},
		{"netzwerk regelmäßig scannen", "network-discovery.html#repeated"},
		{"mode sombre", "settings-and-files.html#general"},
		{"MIB ne charge pas", "mib-not-loading.html"},
		{"walk is slow", "network-tools.html#snmp"},
		{"why does my switch not answer", "network-tools.html#snmp"},
		{"mon switch ne répond pas", "network-tools.html#snmp"},
		{"Drucker antwortet nicht", "network-tools.html#snmp"},
		{"certificat expiré", "network-tools.html#tls"},
		{"horloge", "network-tools.html#clocks"},
		{"wifi password refused by radius", "network-tools.html#radius"},
		{"thresold", "snmp-monitoring.html"}, // a letter short
		{"yubikey", "server-sign-in.html"},
		{"how do I update", "update.html"},
		{"mettre à jour", "update.html"},
		{"mettre à jour sans internet", "update.html#offline"},
		{"offline aktualisieren", "update.html#offline"},
		{"离线更新", "update.html#offline"},
		{"mettre à jour le serveur", "server-install.html#update"},
		{"revenir à la version précédente", "update.html#back"},
		{"rollback", "update.html#back"},
		{"ouvrir le port du serveur", "server-install.html#ports"},
		{"firewall", "server-install.html#ports"},
		{"arrêter le serveur", "server-install.html#service"},
		{"restart the server", "server-install.html#service"},
		// Messages, pasted whole.
		{"usmStatsNotInTimeWindows", "snmpv3-errors.html#not-in-time-window"},
		{"unknown user name", "snmpv3-errors.html#unknown-user-name"},
		{"listen udp :162: bind: permission denied", "snmp-traps-not-received.html"},
	}
	f := book(t).Finder()
	finds := func(in string, f *Finder) {
		for _, c := range asked {
			var got []string
			ok := false
			for i, h := range f.Search(c[0], 3) {
				at := strings.TrimPrefix(h.Address(), Site)
				got = append(got, at)
				ok = ok || i < 3 && strings.HasPrefix(at, c[1])
			}
			if !ok {
				t.Errorf("%s: %q finds %v and not %s", in, c[0], got, c[1])
			}
		}
	}
	finds("en", f)
	// Whatever the language what is in SnmpLens is called in.
	for _, code := range []string{"fr", "de", "es", "zh"} {
		names := interfaceIn(t, code)
		b, err := Load(docsDir(), Tongue{Code: code, Say: func(key string) string { return names[key] }})
		if err != nil {
			t.Fatal(err)
		}
		finds(code, b.Finder())
	}
	if h := f.Search("zzqx", 3); len(h) != 0 {
		t.Errorf("nonsense finds %s", h[0].Address())
	}
}

// What a search shows of a section has the words that found it, and they are where Marks
// says.
func TestWhatIsShownHasTheWordsFound(t *testing.T) {
	f := book(t).Finder()
	for _, h := range f.Search("read community", 5) {
		if len(h.Marks) == 0 {
			t.Errorf("%s: nothing marked in %q", h.Address(), h.Says)
		}
		for _, m := range h.Marks {
			if w := Words(h.Says[m[0]:m[1]]); len(w) == 0 || !h.Words[w[0].Text] {
				t.Errorf("%q is marked", h.Says[m[0]:m[1]])
			}
		}
	}
}

func TestASlipIsSaidAndTwoWordsForOneThingAreNot(t *testing.T) {
	x := NewIndex()
	x.Add(Field{Text: "threshold", Weight: 1})
	x.Add(Field{Text: "passphrase", Weight: 1})
	h := x.Search("thresold")
	if len(h) != 1 || h[0].Doc != 0 || len(h[0].Read) != 1 || h[0].Read[0].Same || h[0].Read[0].As != "threshold" {
		t.Errorf("%+v", h)
	}
	h = x.Search("password")
	if len(h) != 1 || h[0].Doc != 1 || len(h[0].Read) != 1 || !h[0].Read[0].Same {
		t.Errorf("%+v", h)
	}
}

func TestWordsAreCutAsTheyAreCompared(t *testing.T) {
	for in, want := range map[string]string{
		"Été à 1.3.6.1.2.1, v2c":  "ete a 1.3.6.1.2.1 v2c",
		"usmStatsWrongDigests":    "usmstatswrongdigests",
		"无法接收":                    "无法 法接 接收",
		"10.0.0.5:161 — ifTable.": "10.0.0.5 161 iftable",
	} {
		var got []string
		for _, w := range Words(in) {
			got = append(got, w.Text)
			if w.Start >= w.End || w.End > len(in) {
				t.Errorf("%q: %+v", in, w)
			}
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%q is %q", in, strings.Join(got, " "))
		}
	}
}

func FuzzWords(f *testing.F) {
	f.Add("ifOperStatus.3 无法 1.3.")
	f.Fuzz(func(t *testing.T, s string) {
		at := 0
		for _, w := range Words(s) {
			if w.Start < 0 || w.End > len(s) || w.Start >= w.End || w.Start < at-8 {
				t.Fatalf("%q: %+v", s, w)
			}
			at = w.Start
		}
	})
}

func BenchmarkSearch(b *testing.B) {
	bk, err := Load(docsDir(), English)
	if err != nil {
		b.Fatal(err)
	}
	f := bk.Finder()
	for b.Loop() {
		f.Search("my switch does not send traps", 14)
	}
}
