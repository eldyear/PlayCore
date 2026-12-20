//go:build !linux && !windows

package main

import "os/exec"

func startChild(cmd *exec.Cmd) error { return cmd.Start() }
