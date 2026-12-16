//go:build !js

package updater

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"

	"github.com/minio/selfupdate"
)

// applyBinary self-replaces the running executable with the downloaded binary,
// then relaunches it and quits. Used for the portable/raw-binary distributions.
func (s *Service) applyBinary(ctx context.Context, binPath string) error {
	f, err := os.Open(binPath)
	if err != nil {
		return err
	}
	defer f.Close()

	if err := selfupdate.Apply(f, selfupdate.Options{}); err != nil {
		// Best-effort rollback of the partial replacement.
		if rerr := selfupdate.RollbackError(err); rerr != nil {
			return fmt.Errorf("update failed and rollback also failed: %w", rerr)
		}
		return fmt.Errorf("applying update: %w", err)
	}

	s.relaunch(ctx)
	return nil
}

// relaunch starts a fresh copy of the (now updated) executable and quits.
//
// The fresh copy is told to wait for this one. The single-instance lock is
// held until this process exits, and a second instance that finds it held
// hands its arguments over and exits: started without waiting — the copy
// used to be given 300 ms, and shutting the engine down takes longer — the
// updated copy vanished at once and, once this one had quit, nothing was
// running.
func (s *Service) relaunch(ctx context.Context) {
	if exe, err := os.Executable(); err == nil {
		_ = exec.Command(exe, AfterUpdateFlag, strconv.Itoa(os.Getpid())).Start()
	}
	s.quitApp()
}
