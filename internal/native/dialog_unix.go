//go:build !windows && !darwin && !js

package native

import (
	"errors"
	"os/exec"
	"strings"

	"SnmpLens/pkg/portal"
)

// chooseFiles asks the desktop's FileChooser portal, which is GNOME's or
// KDE's own dialog and the only one a Flatpak may show. A desktop with no
// portal running is asked through zenity when it has it; a portal that
// refused is not asked again some other way.
func chooseFiles(c choice) ([]string, error) {
	paths, err := portal.ChooseFiles(portalChoice(c))
	if err == nil || errors.Is(err, portal.ErrRefused) {
		return paths, err
	}
	zenity, lookErr := exec.LookPath("zenity")
	if lookErr != nil {
		return nil, err
	}
	return zenityChoose(zenity, c)
}

func portalChoice(c choice) portal.FileChoice {
	pc := portal.FileChoice{Title: c.title, Name: c.name, Multiple: c.multiple, Directory: c.directory, Save: c.save}
	for _, f := range c.filters {
		pc.Filters = append(pc.Filters, portal.FileFilter{Name: f.DisplayName, Patterns: patternsOf(f)})
	}
	return pc
}

// zenityArgs is the command line asking zenity for c.
func zenityArgs(c choice) []string {
	args := []string{"--file-selection", "--title=" + c.title}
	switch {
	case c.save:
		args = append(args, "--save")
		if c.name != "" {
			args = append(args, "--filename="+c.name)
		}
	case c.directory:
		args = append(args, "--directory")
	case c.multiple:
		args = append(args, "--multiple", "--separator=\n")
	}
	if !c.directory {
		for _, f := range c.filters {
			if ps := patternsOf(f); len(ps) > 0 {
				args = append(args, "--file-filter="+f.DisplayName+" | "+strings.Join(ps, " "))
			}
		}
	}
	return args
}

func zenityChoose(zenity string, c choice) ([]string, error) {
	out, err := exec.Command(zenity, zenityArgs(c)...).Output()
	if err != nil {
		// zenity answers a dismissed dialog with exit status 1.
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return nil, nil
		}
		return nil, err
	}
	var paths []string
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if line != "" {
			paths = append(paths, line)
		}
	}
	return paths, nil
}
