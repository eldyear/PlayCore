package main

import (
	"os/exec"
	"syscall"
)

// dieWithParent — сторожа убили, рабочий процесс не должен остаться держать порт.
func dieWithParent(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
