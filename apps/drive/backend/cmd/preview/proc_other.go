//go:build !unix

package main

import (
	"os/exec"
	"syscall"
)

// The converter runs on Linux only; this lets the module build elsewhere.
func processGroup() *syscall.SysProcAttr { return nil }

func killGroup(cmd *exec.Cmd) error { return cmd.Process.Kill() }
