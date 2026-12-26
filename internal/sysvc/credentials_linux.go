//go:build linux

package sysvc

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// systemd gives a service what is sealed with what only this computer has: its TPM when it
// has one, and a key of its own (systemd-creds). A file of this directory is of no use
// anywhere else, and only root reads it here.
const credstore = "/etc/credstore.encrypted"

func systemdCreds(in []byte, args ...string) ([]byte, error) {
	cmd := exec.Command("systemd-creds", args...)
	var out, errs bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(in), &out, &errs
	if err := cmd.Run(); errors.Is(err, exec.ErrNotFound) {
		return nil, errors.New("this computer's systemd keeps no credentials: that begins with systemd 250")
	} else if err != nil {
		return nil, fmt.Errorf("systemd-creds %s: %v: %s", args[0], err, strings.TrimSpace(errs.String()))
	}
	return out.Bytes(), nil
}

// credential opens the one of a name, and is nil when there is none.
func credential(name string) ([]byte, error) {
	path := filepath.Join(credstore, name)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return systemdCreds(nil, "decrypt", "--name="+name, path, "-")
}

// seal keeps one, once it is known to open.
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
	if back, err := systemdCreds(nil, "decrypt", "--name="+name, next, "-"); err != nil {
		return err
	} else if !bytes.Equal(back, value) {
		return fmt.Errorf("systemd-creds does not give back what it sealed as %s", name)
	}
	return os.Rename(next, path)
}

// ServerCredentials are those of the server's service that there are, opened: what root runs
// beside it is to work from the same database, with the same key.
func ServerCredentials(names []string) (map[string][]byte, error) {
	given := map[string][]byte{}
	for _, name := range names {
		value, err := credential(name)
		if err != nil {
			return nil, err
		}
		if value != nil {
			given[name] = value
		}
	}
	return given, nil
}

// SealServerKey gives the server's service another key, sealed by systemd, and says whether
// that is with a TPM. The one systemd has is given as before beside it until the server has
// changed from one to the other, which it does as it starts: it listens on listen unless its
// unit says where. left are files of its directory that are of no use after that.
func SealServerKey(name, before string, key []byte, listen string, answers func(address string) error, left ...string) (tpm bool, err error) {
	if !IsElevated() {
		return false, errors.New("sealing the server's key needs root: run it with sudo")
	}
	if ServerDir() == "" {
		return false, errors.New("no server is installed as a service here, which systemd would give its key")
	}
	out, err := exec.Command("systemctl", "show", serverUnit, "--no-pager", "--property=ExecStart").Output()
	if err != nil {
		return false, fmt.Errorf("ask systemd: %w", err)
	}
	// A change that was stopped is to be ended first: of the two, the server may need the one
	// before still.
	begun, err := credential(before)
	if err != nil {
		return false, err
	}
	if begun == nil {
		if was, err := credential(name); err != nil {
			return false, err
		} else if was != nil {
			if err := seal(before, was); err != nil {
				return false, err
			}
		}
		if err := seal(name, key); err != nil {
			return false, err
		}
	}
	if err := systemctl("restart", serverUnit); err != nil {
		return false, err
	}
	if err := awaited(cmp.Or(listenOf(string(out)), listen), answers); err != nil {
		return false, fmt.Errorf("%w. No key is lost: they are all where they were, and the new one in %s", err, credstore)
	}
	if err := os.Remove(filepath.Join(credstore, before)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	for _, file := range left {
		if err := os.Remove(filepath.Join(serverDir, file)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	return exec.Command("systemd-creds", "has-tpm2", "--quiet").Run() == nil, nil
}

// listenOf is where a server listens by the command systemd runs, "" when that does not say.
func listenOf(show string) string {
	_, after, _ := strings.Cut(show, " --listen ")
	at, _, _ := strings.Cut(after, " ")
	return at
}
