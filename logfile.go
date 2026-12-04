package main

import (
	"io"
	"log"
	"os"
	"path/filepath"
)

// initLogFile направляет log-вывод одновременно в easylock.log рядом с exe
// и в stdout/stderr (на Windows GUI-сборке консоли нет, поэтому дублируем в файл).
func initLogFile() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(filepath.Dir(exe), "easylock.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return
	}
	// файл первым: в GUI-сборке stdout нет, и MultiWriter остановился бы на его ошибке
	log.SetOutput(io.MultiWriter(f, os.Stdout))
}
