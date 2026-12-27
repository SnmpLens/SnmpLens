//go:build !js

package updater

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"

	"github.com/minio/selfupdate"
)

// applyBinary self-replaces the running executable with the downloaded binary,
// then relaunches it and quits. Used for the portable/raw-binary distributions.
func (s *Service) applyBinary(binPath string) error {
	// Asked before: on Linux this is the name of the file that runs, which the
	// replacement renames and deletes, and the copy started by it never was.
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	f, err := os.Open(binPath)
	if err != nil {
		return err
	}
	defer f.Close()

	if err := selfupdate.Apply(f, selfupdate.Options{TargetPath: exe}); err != nil {
		// Best-effort rollback of the partial replacement.
		if rerr := selfupdate.RollbackError(err); rerr != nil {
			return fmt.Errorf("update failed and rollback also failed: %w", rerr)
		}
		return fmt.Errorf("applying update: %w", err)
	}
	return s.relaunch(exe)
}

// relaunch starts a fresh copy of the (now updated) executable and quits.
//
// The fresh copy is told to wait for this one. The single-instance lock is
// held until this process exits, and a second instance that finds it held
// hands its arguments over and exits: started without waiting — the copy
// used to be given 300 ms, and shutting the engine down takes longer — the
// updated copy vanished at once and, once this one had quit, nothing was
// running.
func (s *Service) relaunch(exe string) error {
	if err := exec.Command(exe, AfterUpdateFlag, strconv.Itoa(os.Getpid())).Start(); err != nil {
		return fmt.Errorf("the new version is in place and does not start by itself, close SnmpLens and open it again: %w", err)
	}
	s.quitApp()
	return nil
}
