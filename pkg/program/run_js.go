//go:build js

package program

import "os/exec"

func runnable(string) error       { return nil }
func runTree(cmd *exec.Cmd) error { return cmd.Run() }
func notOurs(error) bool          { return true }
