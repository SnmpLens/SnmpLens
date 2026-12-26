//go:build linux

package sysvc

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"SnmpLens/pkg/datadir"
)

// systemd gives a service what is sealed with what only this computer has: its TPM when it
// has one, and a key of its own (systemd-creds). A file of this directory is of no use
// anywhere else, and only root reads it here.
//
// The server's unit is told apart what to ask for, and only once something is sealed. Not
// every systemd can give a service anything, one in a container for instance, and a service
// that asks for what it needs not would not start there.
const (
	credstore         = "/etc/credstore.encrypted"
	serverCredentials = serverUnitPath + ".d/snmplens-credentials.conf"
	// setAside is after the name of one that is no longer asked for.
	setAside = ".lost"
)

// passed is what tells systemd to give what a directory holds under some names, "" when it
// holds none.
func passed(dir string, names []string) (conf string, err error) {
	for _, name := range names {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return "", err
		}
		conf += "LoadCredentialEncrypted=" + name + ":" + path + "\n"
	}
	if conf == "" {
		return "", nil
	}
	return "# Written by SnmpLens, for what is sealed in " + dir + ".\n[Service]\n" + conf, nil
}

// passCredentials has systemd give the server, from its next start on, what is sealed under
// some names and nothing else.
func passCredentials(names []string) error {
	conf, err := passed(credstore, names)
	switch {
	case err != nil:
		return err
	case conf == "":
		err = dropCredentials()
	default:
		if err = os.MkdirAll(filepath.Dir(serverCredentials), 0o755); err == nil {
			err = os.WriteFile(serverCredentials, []byte(conf), 0o644)
		}
	}
	if err != nil {
		return err
	}
	return systemctl("daemon-reload")
}

func dropCredentials() error {
	if err := os.Remove(serverCredentials); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	_ = os.Remove(filepath.Dir(serverCredentials)) // when it holds nothing of a person's
	return nil
}

func systemdCreds(in []byte, args ...string) ([]byte, error) {
	cmd := exec.Command("systemd-creds", args...)
	var out, errs bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(in), &out, &errs
	if err := cmd.Run(); errors.Is(err, exec.ErrNotFound) {
		return nil, errors.New("this computer's systemd keeps no credentials: that begins with systemd 250")
	} else if err != nil {
		// Its last line says why. The library of the TPM says much before it.
		said := strings.Split(strings.TrimSpace(errs.String()), "\n")
		return nil, fmt.Errorf("systemd-creds %s: %v: %s", args[0], err, strings.TrimRight(said[len(said)-1], "."))
	}
	return out.Bytes(), nil
}

// credential opens the one of a name, and is nil when there is none.
func credential(name string) ([]byte, error) {
	path := filepath.Join(credstore, name)
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	value, err := systemdCreds(nil, "decrypt", "--name="+name, path, "-")
	if err != nil {
		return nil, fmt.Errorf("%s is sealed, and this computer does not open it: %w", path, err)
	}
	return value, nil
}

// seal keeps one, once systemd is seen to give it to a service of the server's account.
func seal(name string, value []byte) error {
	if err := os.MkdirAll(credstore, 0o700); err != nil {
		return err
	}
	path := filepath.Join(credstore, name)
	next := path + ".new"
	defer os.Remove(next)
	// Of the TPM, and not of how the computer was started: an update of its firmware would
	// otherwise lock the server out.
	if _, err := systemdCreds(value, "encrypt", "--name="+name, "--tpm2-pcrs=", "-", next); err != nil {
		return err
	}
	cmd := exec.Command("systemd-run", "--pipe", "--wait", "--quiet", "--collect", "--property=User="+serverUser,
		"--property=LoadCredentialEncrypted="+name+":"+next, "/bin/sh", "-c", `cat "$CREDENTIALS_DIRECTORY/$0"`, name)
	if back, err := cmd.Output(); err != nil || !bytes.Equal(back, value) {
		return fmt.Errorf("systemd seals a credential here and does not give it to a service, as in some containers: the server would not start with it, and nothing is changed (%v)", err)
	}
	if err := os.Rename(next, path); err != nil {
		return err
	}
	// On the disk for good: what is sealed with the key in it next may be on another
	// computer, which goes on when the power of this one is cut.
	f, err := os.Open(path)
	if err == nil {
		err = errors.Join(f.Sync(), f.Close())
	}
	datadir.SyncDir(credstore)
	return err
}

// ServerCredentials are those of the server's service that there are, opened: what root runs
// beside it is to work from the same database, with the same key. shut says why this computer
// does not open the others: its TPM was changed or reset, or its disk is another's.
func ServerCredentials(names []string) (given map[string][]byte, shut map[string]error) {
	given, shut = map[string][]byte{}, map[string]error{}
	for _, name := range names {
		if value, err := credential(name); err != nil {
			shut[name] = err
		} else if value != nil {
			given[name] = value
		}
	}
	return given, shut
}

// SetAside has the server's service ask no longer for some of names, which this computer does
// not open. They are kept under another name, for whoever finds that TPM again.
func SetAside(some, names []string) error {
	for _, name := range some {
		path := filepath.Join(credstore, name)
		if err := os.Rename(path, path+setAside); err != nil {
			return err
		}
	}
	return passCredentials(names)
}

// given says whether systemd has given the server that runs what it keeps sealed under a
// name.
func given(name string) bool {
	sealed, err := credential(name)
	if err != nil || sealed == nil {
		return false
	}
	has, err := os.ReadFile(filepath.Join("/run/credentials", serverUnit, name))
	return err == nil && bytes.Equal(has, sealed)
}

// serverHas says whether the server that runs was started with a variable set.
func serverHas(variable string) bool {
	pid, err := exec.Command("systemctl", "show", "--property=MainPID", "--value", serverUnit).Output()
	if err != nil {
		return false
	}
	env, err := os.ReadFile(filepath.Join("/proc", strings.TrimSpace(string(pid)), "environ"))
	return err == nil && slices.ContainsFunc(strings.Split(string(env), "\x00"), func(set string) bool {
		return strings.HasPrefix(set, variable+"=") && set != variable+"="
	})
}

// SealServerKey gives the server's service another key, sealed by systemd, and says whether
// that is with a TPM. The one systemd has is given beside it until the server has changed
// from one to the other, which it does as it starts and before it answers. Nothing is deleted
// until systemd is seen to have given the new one.
func SealServerKey(s Sealing) (tpm bool, err error) {
	if !IsElevated() {
		return false, errors.New("sealing the server's key needs root: run it with sudo")
	}
	if ServerDir() == "" {
		return false, errors.New("no server is installed as a service here, which systemd would give its key")
	}
	if serverHas(s.Variable) {
		return false, fmt.Errorf("the server is given its key by %s, which comes before what systemd would give it: nothing is changed", s.Variable)
	}
	// A change that was stopped is to be ended first: of the two, the server may need the one
	// before still. One stopped before there were two had not begun.
	is, err := credential(s.Name)
	if err != nil {
		return false, err
	}
	before, err := credential(s.Before)
	if err != nil {
		return false, err
	}
	if before == nil || bytes.Equal(before, is) {
		if is != nil {
			if err := seal(s.Before, is); err != nil {
				return false, err
			}
		}
		if err := seal(s.Name, s.Key); err != nil {
			return false, err
		}
	}
	if err := passCredentials(s.Names); err != nil {
		return false, err
	}
	if err := systemctl("restart", serverUnit); err != nil {
		return false, err
	}
	if err = awaited(s.Answers); err == nil && !given(s.Name) {
		err = errors.New("systemd sealed a key and has not given it to the server, which goes on with the one it had")
	}
	if err != nil {
		return false, fmt.Errorf("%w. No key is lost: they are all where they were, and the new one in %s", err, credstore)
	}
	// It is no longer asked for before it goes, or the server would not start again.
	if err := passCredentials(slices.DeleteFunc(slices.Clone(s.Names), func(name string) bool { return name == s.Before })); err != nil {
		return false, err
	}
	left := []string{filepath.Join(credstore, s.Before)}
	for _, file := range s.Left {
		left = append(left, filepath.Join(serverDir, file))
	}
	for _, file := range left {
		if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	return exec.Command("systemd-creds", "has-tpm2", "--quiet").Run() == nil, nil
}
