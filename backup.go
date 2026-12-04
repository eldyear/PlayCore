package main

import (
	"log"
	"os"
	"path/filepath"
	"sort"
	"time"
)

const keepBackups = 14

// tickMaintenance — чистка устаревших записей и ежедневная копия базы.
func tickMaintenance() {
	now := nowUnix()
	db.Exec("DELETE FROM auth_sessions WHERE expires_at < ?", now)
	db.Exec("DELETE FROM pc_commands WHERE created_at < ?", now-7*86400)
	db.Exec("DELETE FROM pc_messages WHERE created_at < ?", now-7*86400)
	if err := backupDB(); err != nil {
		log.Printf("резервная копия не создана: %v", err)
	}
}

// backupDB сохраняет data/backups/vexel-ДАТА.db раз в сутки (только SQLite).
func backupDB() error {
	if db.driver == "postgres" {
		return nil
	}
	dir := filepath.Join(dataDir(), "backups")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, "vexel-"+time.Now().Format("2006-01-02")+".db")
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	tmp := path + ".tmp"
	os.Remove(tmp)
	if _, err := db.Exec("VACUUM INTO ?", tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	files, _ := filepath.Glob(filepath.Join(dir, "vexel-*.db"))
	sort.Strings(files)
	for len(files) > keepBackups {
		os.Remove(files[0])
		files = files[1:]
	}
	return nil
}
