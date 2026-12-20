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

// backupBeforeUpdate — копия перед обновлением сервера, хранятся последние пять.
func backupBeforeUpdate(ver string) error {
	if db.driver == "postgres" {
		return nil // pg_dump — на владельце, панель об этом предупреждает
	}
	dir := filepath.Join(dataDir(), "backups")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, "update-"+time.Now().Format("2006-01-02-150405")+"-"+ver+".db")
	if _, err := db.Exec("VACUUM INTO ?", path); err != nil {
		return err
	}
	pruneFiles(filepath.Join(dir, "update-*.db"), 5)
	return nil
}

const dbVersionKey = "db_version" // какой версией сервера база открывалась последний раз

// backupOldVersion копирует базу до миграций, если прошлый раз с ней работала другая версия, — как бы
// сервер ни обновили: из панели, установщиком или заменой файла.
func backupOldVersion() {
	if !columnExists("settings", "key") {
		return // новая база
	}
	prev := getSetting(dbVersionKey, "old")
	if prev == version {
		return
	}
	if err := backupBeforeUpdate(prev); err != nil {
		log.Printf("ВНИМАНИЕ: копия базы перед обновлением не создана: %v", err)
		return
	}
	log.Printf("база версии %s скопирована в backups перед переходом на %s", prev, version)
}

func pruneFiles(pattern string, keep int) {
	files, _ := filepath.Glob(pattern)
	sort.Strings(files)
	for len(files) > keep {
		os.Remove(files[0])
		files = files[1:]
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
	pruneFiles(filepath.Join(dir, "vexel-*.db"), keepBackups)
	return nil
}
