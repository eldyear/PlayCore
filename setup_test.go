package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

func TestClockMovedBack(t *testing.T) {
	e := newEnv(t)
	r := e.ok("POST", "/api/sessions", M{"pc_id": e.pc, "minutes": 60, "method": "cash"})
	id := int64(r["session"].(M)["id"].(float64))
	before, _ := loadSession(db, id)

	applyClockJump(-30 * time.Minute)
	s, _ := loadSession(db, id)
	if s.EndsAt != before.EndsAt-1800 || s.StartedAt != before.StartedAt-1800 || s.PausedAt != 0 {
		t.Fatalf("сеанс не сдвинут: %d → %d", before.EndsAt, s.EndsAt)
	}
	applyClockJump(time.Hour) // сон или перевод вперёд — сеанс не трогаем
	applyClockJump(-time.Second)
	if s2, _ := loadSession(db, id); s2.EndsAt != s.EndsAt {
		t.Fatal("сеанс сдвинут зря")
	}

	e.ok("POST", "/api/sessions/"+itoa(id)+"/pause", nil)
	p, _ := loadSession(db, id)
	applyClockJump(-30 * time.Minute)
	if p2, _ := loadSession(db, id); p2.EndsAt-p2.PausedAt != p.EndsAt-p.PausedAt || p2.PausedAt != p.PausedAt-1800 {
		t.Fatal("остаток на паузе изменился")
	}
}

func TestBackupBeforeNewVersion(t *testing.T) {
	newEnv(t)
	if db.driver == "postgres" {
		t.Skip()
	}
	list := func() []string { f, _ := filepath.Glob(filepath.Join(dataDir(), "backups", "update-*")); return f }
	if len(list()) != 0 {
		t.Fatal("копия новой базы не нужна")
	}
	db.Exec("DELETE FROM settings WHERE key = ?", dbVersionKey) // база до 1.2.0
	db.Close()
	initDB()
	if f := list(); len(f) != 1 || !strings.HasSuffix(f[0], "-old.db") {
		t.Fatal("нет копии перед обновлением", f)
	}
	db.Close()
	initDB()
	if len(list()) != 1 {
		t.Fatal("при обычном перезапуске копия не нужна")
	}
}

func TestImportServer(t *testing.T) {
	newEnv(t)
	if db.driver == "postgres" {
		t.Skip()
	}
	from, home := t.TempDir(), filepath.Join(t.TempDir(), "Vexel Server")
	db.Exec("INSERT INTO clients (name, balance, created_at) VALUES ('Айбек', 340.5, 1)")
	os.MkdirAll(filepath.Join(from, "data", "covers"), 0755)
	if _, err := db.Exec("VACUUM INTO ?", filepath.Join(from, "data", "readyboard.db")); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(from, "data", "covers", "cs2.jpg"), []byte("x"), 0644)
	os.WriteFile(filepath.Join(from, ".env"), []byte("PORT=8081\n"), 0644)

	if _, err := importServer(t.TempDir(), home); err == nil {
		t.Fatal("пустая папка — не сервер")
	}
	os.WriteFile(filepath.Join(from, "data", "covers", "bad"), nil, 0)
	if os.Geteuid() != 0 { // недочитанный файл: копия убрана, перенос можно повторить
		if _, err := importServer(from, home); err == nil {
			t.Fatal("ошибка копирования не замечена")
		}
		if _, err := os.Stat(filepath.Join(home, "data")); err == nil {
			t.Fatal("осталась незаконченная копия")
		}
	}
	os.Remove(filepath.Join(from, "data", "covers", "bad"))
	if _, err := importServer(from, from); err == nil {
		t.Fatal("перенос в ту же папку")
	}
	text, err := importServer(from, home)
	if err != nil || !strings.Contains(text, "клиентов 1 (на балансах 340.50)") {
		t.Fatal(text, err)
	}
	for _, f := range []string{".env", "data/covers/cs2.jpg"} {
		if _, err := os.Stat(filepath.Join(home, f)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := importServer(from, home); err == nil {
		t.Fatal("второй перенос затёр бы новую базу")
	}
}

func TestNewClubSetup(t *testing.T) {
	newEnv(t)
	if db.driver == "postgres" {
		t.Skip()
	}
	db.Close()
	home := t.TempDir()
	t.Setenv(envHome, home)
	for _, k := range []string{"DB_PATH", "DB_DRIVER", "CLUB_NAME", "ADMIN_USER", "PORT", "CURRENCY", "REQUIRE_SHIFT"} {
		t.Setenv(k, "") // вернёт прежние значения после теста
	}
	file := filepath.Join(home, "setup.txt")
	var b []byte
	for _, u := range utf16.Encode([]rune("\ufeffmode=new\r\nclub=Клуб \"Орда\" $1\r\nuser=root\r\npass=па=роль $x\r\nport=8090\r\n")) {
		b = append(b, byte(u), byte(u>>8))
	}
	os.WriteFile(file, b, 0600)
	p, err := readSetup(file)
	if err != nil || p.Pass != "па=роль $x" || p.Club != `Клуб "Орда" $1` {
		t.Fatalf("%+v %v", p, err)
	}
	if err := newClub(home, p); err != nil {
		t.Fatal(err)
	}
	env, _ := os.ReadFile(filepath.Join(home, ".env"))
	if strings.Contains(string(env), "роль") {
		t.Fatal("пароль попал в .env")
	}
	os.Unsetenv("CLUB_NAME")
	loadEnv()
	if os.Getenv("CLUB_NAME") != p.Club {
		t.Fatalf("название клуба исказилось: %q", os.Getenv("CLUB_NAME"))
	}
	initDB()
	var hash string
	db.QueryRow("SELECT password_hash FROM users WHERE username = 'root'").Scan(&hash)
	if !checkPassword(hash, p.Pass) {
		t.Fatal("пароль не подходит")
	}
	if newClub(home, p) == nil {
		t.Fatal("повторная установка затёрла бы базу")
	}
}
