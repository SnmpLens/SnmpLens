package cli

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"SnmpLens/internal/app"
)

func read(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("../../" + name)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(raw), "\r\n", "\n") // as git writes them on Windows
}

// The image is built with the Go that go.mod names, as everything else is: Dependabot moves
// one and not the other.
func TestTheImageIsBuiltWithOurGo(t *testing.T) {
	toolchain := regexp.MustCompile(`(?m)^toolchain go(\S+)$`).FindStringSubmatch(read(t, "go.mod"))
	image := regexp.MustCompile(`golang:([0-9.]+)-alpine@sha256:[0-9a-f]{64} AS build`).FindStringSubmatch(read(t, "build/docker/Dockerfile"))
	if toolchain == nil || image == nil || toolchain[1] != image[1] {
		t.Errorf("go.mod has %q and the Dockerfile %q", toolchain, image)
	}
}

// What the server embeds is among what the image is built from, which leaves out everything
// that is not named.
func TestTheImageIsGivenWhatTheServerEmbeds(t *testing.T) {
	given := regexp.MustCompile(`(?m)^!(\S+)$`).FindAllStringSubmatch(read(t, "build/docker/Dockerfile.dockerignore"), -1)
	embedded := regexp.MustCompile(`(?m)^//go:embed (\S+)$`).FindAllStringSubmatch(read(t, "embeds.go")+read(t, "embeds_server.go"), -1)
	if len(embedded) < 3 {
		t.Fatalf("only %v", embedded)
	}
	for _, e := range embedded {
		if !slices.ContainsFunc(given, func(g []string) bool { return e[1] == g[1] || strings.HasPrefix(e[1], g[1]+"/") }) {
			t.Errorf("%s is embedded and is not given to the image", e[1])
		}
	}
}

// What the image and the example of compose.yaml say to the server is something it reads: a
// variable or a command typed wrong there is a server that starts without what was meant.
func TestTheContainerSaysWhatTheServerReads(t *testing.T) {
	image, compose := read(t, "build/docker/Dockerfile"), read(t, "build/docker/compose.yaml")
	named := regexp.MustCompile(`SNMPLENS_[A-Z_]+`).FindAllString(image+compose, -1)
	if len(named) < 6 {
		t.Fatalf("only %v", named)
	}
	for _, name := range named {
		if !slices.Contains(variables, name) {
			t.Errorf("%s means nothing to a server", name)
		}
	}
	port := strconv.Itoa(app.DefaultServerPort)
	if !strings.Contains(image, "EXPOSE "+port+"/tcp") || !strings.Contains(compose, `"`+port+":"+port+`"`) {
		t.Errorf("windows connect to %s, which is not what is open", port)
	}
	said := regexp.MustCompile(`(?m)(?:snmplens server|--rm -T server) (.+)$`).FindAllStringSubmatch(compose, -1)
	if len(said) < 5 {
		t.Fatalf("only %v", said)
	}
	for _, s := range append(said, []string{"", "check"}) {
		words := strings.Fields(regexp.MustCompile(` [<>] .*$`).ReplaceAllString(s[1], ""))
		if words[0] == "--help" {
			continue
		}
		name := words[0]
		if _, ok := serverCommands[name]; !ok && len(words) > 1 {
			name += " " + words[1]
		}
		command, ok := serverCommands[name]
		if !ok {
			t.Errorf("there is no command %q", words)
			continue
		}
		for _, w := range words {
			if flag, is := strings.CutPrefix(w, "--"); is && !slices.Contains(command.flags, flag) {
				t.Errorf("%q takes no --%s", name, flag)
			}
		}
	}
	if !strings.Contains(image, `CMD ["snmplens", "server", "check"]`) {
		t.Error("the container is not asked whether its server answers")
	}
}
