package main

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/joho/godotenv"
)

// Настройка сервера из установщика VexelServerSetup.exe (server-installer/server.nsi). Здесь — всё, что не
// зависит от Windows: новый клуб и перенос данных из прежней папки. Служба и процессы — setup_windows.go.
//
// При переносе прежняя папка только читается: файлы копируются, копия проверяется. Не получилось — прежний
// сервер остаётся на месте со всеми данными.

type setupParams struct {
	Mode, From, Club, User, Pass, Port string
}

// readSetup читает файл «ключ=значение» в UTF-16 — так пишет NSIS.
func readSetup(path string) (setupParams, error) {
	var p setupParams
	b, err := os.ReadFile(path)
	if err != nil {
		return p, err
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
	}
	text := strings.TrimPrefix(string(utf16.Decode(u)), "\ufeff")
	for _, line := range strings.Split(text, "\n") {
		k, v, _ := strings.Cut(strings.TrimRight(line, "\r"), "=")
		switch k {
		case "mode":
			p.Mode = v
		case "from":
			p.From = strings.TrimRight(strings.TrimSpace(v), `\/`)
		case "club":
			p.Club = strings.TrimSpace(v)
		case "user":
			p.User = strings.TrimSpace(v)
		case "pass":
			p.Pass = v
		case "port":
			p.Port = strings.TrimSpace(v)
		}
	}
	return p, nil
}

// newClub создаёт .env, базу и первого пользователя. Пароль в файл не пишется: в базе лежит его хеш.
func newClub(home string, p setupParams) error {
	if _, err := os.Stat(filepath.Join(home, "data", "readyboard.db")); err == nil {
		return errors.New("в этой папке уже есть база Vexel. Выберите «Перенести данные» или другую папку")
	}
	if n, err := strconv.Atoi(p.Port); err != nil || n < 1 || n > 65535 {
		return errors.New("порт — число от 1 до 65535, обычно 8080")
	}
	if p.Club == "" || p.User == "" {
		return errors.New("укажите название клуба и логин")
	}
	if len([]rune(p.Pass)) < 6 {
		return errors.New("пароль — не короче 6 символов")
	}
	env := map[string]string{"DB_DRIVER": "sqlite", "DB_PATH": "./data/readyboard.db", "CLUB_NAME": p.Club,
		"ADMIN_USER": p.User, "PORT": p.Port, "CURRENCY": "KGS", "REQUIRE_SHIFT": "1"}
	if err := godotenv.Write(env, filepath.Join(home, ".env")); err != nil {
		return err
	}
	for k, v := range env {
		os.Setenv(k, v)
	}
	initDB()
	defer db.Close()
	seedAdmin(p.User, p.Pass)
	seedTariffs()
	seedSettings()
	seedClub()
	return nil
}

// checkImport — похоже ли это на папку прежнего сервера.
func checkImport(from, home string) error {
	if from == "" {
		return errors.New("укажите папку прежнего сервера")
	}
	if strings.EqualFold(filepath.Clean(from), filepath.Clean(home)) {
		return errors.New("прежний сервер лежит в той же папке, куда идёт установка. Выберите для установки другую папку")
	}
	_, dataErr := os.Stat(filepath.Join(from, "data"))
	_, envErr := os.Stat(filepath.Join(from, ".env"))
	if dataErr != nil && envErr != nil {
		return errors.New("в папке " + from + " нет сервера Vexel: нет ни data, ни .env")
	}
	if _, err := os.Stat(filepath.Join(home, "data", "readyboard.db")); err == nil {
		return errors.New("в новой папке уже есть база Vexel, перенос затёр бы её")
	}
	return nil
}

// importServer копирует .env и data из прежней папки и сверяет базы. Прежний сервер должен быть остановлен.
func importServer(from, home string) (string, error) {
	if err := checkImport(from, home); err != nil {
		return "", err
	}
	text, err := copyServer(from, home)
	if err != nil {
		dropCopy(home) // иначе незаконченная копия помешала бы повторить перенос
	}
	return text, err
}

// dropCopy удаляет то, что эта же установка только что создала: до неё базы в папке не было.
func dropCopy(home string) {
	os.RemoveAll(filepath.Join(home, "data"))
	os.Remove(filepath.Join(home, ".env"))
}

func copyServer(from, home string) (string, error) {
	envFile := filepath.Join(from, ".env")
	if _, err := os.Stat(envFile); err == nil {
		if err := copyFile(envFile, filepath.Join(home, ".env")); err != nil {
			return "", err
		}
	}
	if err := copyTree(filepath.Join(from, "data"), filepath.Join(home, "data")); err != nil {
		return "", fmt.Errorf("данные не скопированы: %w", err)
	}
	env, _ := godotenv.Read(envFile)
	if strings.EqualFold(env["DB_DRIVER"], "postgres") {
		return "База PostgreSQL осталась на своём месте.", nil
	}
	path := env["DB_PATH"]
	if path == "" {
		path = "./data/readyboard.db"
	}
	if filepath.IsAbs(path) {
		return "База осталась на своём месте: " + path, nil
	}
	dst := filepath.Join(home, path)
	if _, err := os.Stat(dst); err != nil { // база лежала не в data
		for _, ext := range []string{"", "-wal"} {
			if err := copyFile(filepath.Join(from, path)+ext, dst+ext); err != nil && ext == "" {
				return "", fmt.Errorf("база не найдена: %w", err)
			}
		}
	}
	was, err := dbTotals(filepath.Join(from, path))
	if err != nil {
		return "", fmt.Errorf("прежняя база не читается: %w", err)
	}
	now, err := dbTotals(dst)
	if err != nil {
		return "", fmt.Errorf("копия базы повреждена: %w", err)
	}
	if was != now {
		return "", fmt.Errorf("копия отличается от прежней базы (было: %s; стало: %s)", was, now)
	}
	return "Перенесено: " + now.String() + ".", nil
}

type totals struct {
	Clients, Sessions, Transactions, Shifts int64
	Balance, Money                          float64
}

func (t totals) String() string {
	return fmt.Sprintf("клиентов %d (на балансах %.2f), сеансов %d, операций кассы %d на %.2f, смен %d",
		t.Clients, t.Balance, t.Sessions, t.Transactions, t.Money, t.Shifts)
}

func dbTotals(path string) (totals, error) {
	var t totals
	if _, err := os.Stat(path); err != nil {
		return t, err
	}
	d, err := sql.Open("sqlite", path)
	if err != nil {
		return t, err
	}
	defer d.Close()
	d.SetMaxOpenConns(1)
	d.Exec("PRAGMA busy_timeout = 5000")
	var ok string
	if err := d.QueryRow("PRAGMA integrity_check").Scan(&ok); err != nil {
		return t, err
	}
	if ok != "ok" {
		return t, errors.New(ok)
	}
	err = d.QueryRow(`SELECT (SELECT COUNT(*) FROM clients), (SELECT COALESCE(SUM(balance),0) FROM clients),
		(SELECT COUNT(*) FROM sessions), (SELECT COUNT(*) FROM transactions), (SELECT COALESCE(SUM(amount),0) FROM transactions),
		(SELECT COUNT(*) FROM shifts)`).Scan(&t.Clients, &t.Balance, &t.Sessions, &t.Transactions, &t.Money, &t.Shifts)
	t.Balance, t.Money = round2(t.Balance), round2(t.Money)
	return t, err
}

func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if rel == "updates" { // прежние пакеты новой версии не нужны
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(to, rel), 0700)
		}
		return copyFile(p, filepath.Join(to, rel))
	})
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(to), 0700); err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Sync(), out.Close())
}

// lanURLs — адреса этого компьютера в сети клуба: их вводят в мастере на игровых ПК.
func lanURLs(port string) []string {
	var list []string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsPrivate() && len(list) < 3 {
			list = append(list, "http://"+n.IP.String()+":"+port)
		}
	}
	return list
}
