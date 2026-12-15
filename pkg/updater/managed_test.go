package updater

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// A downstream build from source says what updates it, and that wins over
// whatever the platform finds: Flathub's copy is a Flatpak like SnmpLens's own
// bundle, and would otherwise be sent to that bundle.
func TestTheChannelABuildWasMadeForUpdatesIt(t *testing.T) {
	t.Setenv("FLATPAK_ID", "")
	for _, c := range []struct {
		channel string
		want    route
		ok      bool
	}{
		{"", route{}, false},
		{"  ", route{}, false},
		{"flathub", managedBy(managerFlathub, "", "flatpak update com.snmplens.SnmpLens"), true},
		{"Flathub", managedBy(managerFlathub, "", "flatpak update com.snmplens.SnmpLens"), true},
		{"scoop", managedBy(managerScoop, "", "scoop update snmplens"), true},
		{"choco", managedBy(managerChoco, "", "choco upgrade snmplens"), true},
		{"brew", managedBy(managerBrew, "", "brew upgrade --cask snmplens"), true},
		// A channel the updater knows no command for is named as it is written.
		{"nixpkgs", managedBy("nixpkgs", "", ""), true},
		{" Debian ", managedBy("Debian", "", ""), true},
	} {
		got, ok := channelRoute(c.channel)
		if ok != c.ok || got != c.want {
			t.Errorf("Channel %q: got (%+v, %v), want (%+v, %v)", c.channel, got, ok, c.want, c.ok)
		}
	}

	t.Setenv("FLATPAK_ID", "com.snmplens.SnmpLens.Devel")
	if got, _ := channelRoute("flathub"); got.command != "flatpak update com.snmplens.SnmpLens.Devel" {
		t.Errorf("the command names another ID than the sandbox's: %q", got.command)
	}

	saved := Channel
	t.Cleanup(func() { Channel = saved })
	Channel = "flathub"
	if got := plan(); got.mode != applyManaged || got.manager != managerFlathub {
		t.Errorf("plan ignored the Channel: %+v", got)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A managed copy is told about the release, offered nothing to install, and
// DownloadAndApply refuses without fetching a byte.
func TestAManagedCopyIsToldAndNotUpdated(t *testing.T) {
	savedVersion, savedChannel := Version, Channel
	t.Cleanup(func() { Version, Channel = savedVersion, savedChannel })
	Version, Channel = "v1.11.0", "scoop"

	var fetched []string
	s := NewService("SnmpLens", "SnmpLens")
	s.client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		fetched = append(fetched, r.URL.String())
		// A release with no asset for any platform: a managed copy needs none.
		body := `{"tag_name":"v1.12.0","body":"notes","html_url":"https://github.com/SnmpLens/SnmpLens/releases/tag/v1.12.0","assets":[]}`
		return &http.Response{StatusCode: http.StatusOK, Status: "200 OK",
			Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})}

	info, err := s.CheckForUpdate()
	if err != nil {
		t.Fatal(err)
	}
	if !info.Available || info.LatestVersion != "1.12.0" {
		t.Errorf("the release was not announced: %+v", info)
	}
	if !info.Managed || info.Manager != managerScoop || info.UpdateCommand != "scoop update snmplens" {
		t.Errorf("the check does not say what updates the copy: %+v", info)
	}
	if info.CanSelfApply || info.AssetURL != "" || info.AssetName != "" {
		t.Errorf("a managed copy was offered something to install: %+v", info)
	}

	fetched = nil
	err = s.DownloadAndApply()
	if err == nil || !strings.Contains(err.Error(), "scoop") {
		t.Errorf("DownloadAndApply did not refuse, naming Scoop: %v", err)
	}
	if len(fetched) != 0 {
		t.Errorf("a refused update fetched %v", fetched)
	}

}
