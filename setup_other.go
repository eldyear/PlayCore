//go:build !windows

package main

import "os"

func windowsCommand([]string, chan os.Signal) {}
func openPanelIfService()                     {}
func asService() bool                         { return false }
