package main

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/joho/godotenv"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	serviceName = "VexelServer"
	envService  = "VEXEL_SERVICE"
	firewall    = "Vexel Server"
)

func asService() bool { return os.Getenv(envService) == "1" }

// windowsCommand: easylock.exe -service | -find ФАЙЛ | -setup ФАЙЛ РЕЗУЛЬТАТ | -remove. Своё выполняет и завершает программу.
func windowsCommand(args []string, stop chan os.Signal) {
	var err error
	switch {
	case args[0] == "-service":
		os.Setenv(envService, "1")
		loadEnv()
		err = svc.Run(serviceName, &service{stop})
	case args[0] == "-find" && len(args) > 1:
		err = writeUTF16(args[1], findServer())
	case args[0] == "-setup" && len(args) > 2:
		var text string
		if text, err = runSetup(args[1]); err != nil {
			text = "\r\n" + err.Error()
		}
		writeUTF16(args[2], text)
	case args[0] == "-remove":
		err = removeService()
	default:
		return
	}
	if err != nil {
		log.Printf("%s: %v", args[0], err)
		os.Exit(1)
	}
	os.Exit(0)
}

// --- Служба ---

type service struct{ stop chan os.Signal }

func (s *service) Execute(_ []string, req <-chan svc.ChangeRequest, st chan<- svc.Status) (bool, uint32) {
	done := make(chan int, 1)
	go func() { done <- supervise(s.stop) }()
	st <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case code := <-done:
			return true, uint32(max(code, 0))
		case c := <-req:
			switch c.Cmd {
			case svc.Interrogate:
				st <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				st <- svc.Status{State: svc.StopPending, WaitHint: 15000}
				select {
				case s.stop <- syscall.SIGTERM:
				default:
				}
			}
		}
	}
}

func installService(exe string) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		s, err = m.CreateService(serviceName, exe, mgr.Config{
			DisplayName: "Vexel — сервер клуба", Description: "Панель администратора, сеансы и касса Vexel.",
			StartType: mgr.StartAutomatic, ErrorControl: mgr.ErrorNormal}, "-service")
		if err != nil {
			return err
		}
	} else if cfg, err := s.Config(); err == nil { // переустановка в другую папку
		cfg.BinaryPathName = `"` + exe + `" -service`
		cfg.StartType = mgr.StartAutomatic
		if err := s.UpdateConfig(cfg); err != nil {
			s.Close()
			return err
		}
	}
	defer s.Close()
	again := mgr.RecoveryAction{Type: mgr.ServiceRestart, Delay: 5 * time.Second}
	if err := s.SetRecoveryActions([]mgr.RecoveryAction{again, again, again}, 86400); err != nil {
		log.Printf("служба: перезапуск после сбоя не настроен: %v", err)
	}
	if err := s.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return err
	}
	return nil
}

func stopService(s *mgr.Service) {
	s.Control(svc.Stop)
	for i := 0; i < 60; i++ {
		if q, err := s.Query(); err != nil || q.State == svc.Stopped {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func removeService() error {
	quiet("netsh", "advfirewall", "firewall", "delete", "rule", "name="+firewall)
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return nil // уже удалена
	}
	defer s.Close()
	stopService(s)
	return s.Delete()
}

// openPanelIfService: сервер работает службой, второй экземпляр только спорил бы с ней за порт.
func openPanelIfService() {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return
	}
	defer windows.CloseServiceHandle(m)
	s, err := windows.OpenService(m, windows.StringToUTF16Ptr(serviceName), windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return
	}
	windows.CloseServiceHandle(s)
	openBrowser("http://localhost:" + getPort())
	os.Exit(0)
}

// --- Установка ---

func runSetup(file string) (string, error) {
	p, err := readSetup(file)
	if err != nil {
		return "", err
	}
	home, err := exeDir()
	if err != nil {
		return "", err
	}
	self, _ := os.Executable()
	var report, oldExe string
	switch p.Mode {
	case "new":
		if answers(p.Port) {
			return "", errors.New("порт " + p.Port + " занят другой программой. Закройте её или выберите другой порт")
		}
		if err := newClub(home, p); err != nil {
			return "", err
		}
	case "import":
		if err := checkImport(p.From, home); err != nil {
			return "", err
		}
		oldExe = stopServer(p.From)
		if report, err = importServer(p.From, home); err != nil {
			startAgain(oldExe)
			return "", err
		}
	}
	godotenv.Load(filepath.Join(home, ".env"))
	port := getPort()
	undo := func(err error) (string, error) {
		removeService()
		if p.Mode != "upgrade" {
			dropCopy(home)
		}
		startAgain(oldExe)
		return "", err
	}
	if p.Mode != "upgrade" && answers(port) {
		return undo(errors.New("порт " + port + " занят другой программой. Закройте её или выберите другой порт"))
	}
	if err := installService(self); err != nil {
		return undo(fmt.Errorf("служба не создана: %w", err))
	}
	if !waitPanel(port, 90*time.Second) {
		if p.Mode == "upgrade" {
			return "", errors.New("сервер не ответил за полторы минуты. Подробности: " + filepath.Join(home, "easylock.log"))
		}
		return undo(errors.New("сервер не запустился. Подробности: " + filepath.Join(home, "easylock.log")))
	}
	quiet("netsh", "advfirewall", "firewall", "delete", "rule", "name="+firewall)
	if err := quiet("netsh", "advfirewall", "firewall", "add", "rule", "name="+firewall, "dir=in", "action=allow", "protocol=TCP", "localport="+port); err != nil {
		report += "\r\nБрандмауэр не настроен: откройте порт " + port + " вручную."
	}
	if p.Mode == "import" {
		retire(p.From, oldExe)
		report += "\r\nПрежняя папка не тронута, это запасная копия: " + p.From
	}
	report += "\r\nПанель на этом компьютере: http://localhost:" + port
	if urls := lanURLs(port); len(urls) > 0 {
		report += "\r\nАдрес для игровых ПК: " + strings.Join(urls, " или ")
	}
	// первая строка — порт: по ней установщик делает ярлык панели
	return port + "\r\n" + strings.TrimSpace(report), nil
}

// retire не даёт прежнему серверу запуститься снова: у него осталась бы своя, старая касса.
func retire(from, exe string) {
	if exe == "" {
		exe = filepath.Join(from, "easylock.exe")
	}
	if _, err := os.Stat(exe); err == nil {
		if err := os.Rename(exe, exe+".old"); err != nil {
			log.Printf("прежний сервер не переименован: %v", err)
		}
	}
	for _, v := range []string{"APPDATA", "ProgramData"} {
		dir := filepath.Join(os.Getenv(v), `Microsoft\Windows\Start Menu\Programs\Startup`)
		links, _ := filepath.Glob(filepath.Join(dir, "*.lnk"))
		for _, l := range links {
			if b, err := os.ReadFile(l); err == nil && mentions(b, filepath.Base(exe)) {
				log.Printf("автозапуск прежнего сервера убран: %s (ошибка: %v)", l, os.Rename(l, filepath.Join(from, filepath.Base(l))))
			}
		}
	}
}

// mentions ищет имя файла в ярлыке: путь хранится там в ANSI или UTF-16.
func mentions(b []byte, name string) bool {
	var wide strings.Builder
	for _, u := range utf16.Encode([]rune(strings.ToLower(name))) {
		wide.WriteByte(byte(u))
		wide.WriteByte(byte(u >> 8))
	}
	low := strings.ToLower(string(b))
	return strings.Contains(low, strings.ToLower(name)) || strings.Contains(low, wide.String())
}

func startAgain(exe string) {
	if exe == "" {
		return
	}
	cmd := exec.Command(exe)
	cmd.Dir = filepath.Dir(exe)
	cmd.Start()
}

func answers(port string) bool {
	c := http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get("http://127.0.0.1:" + port + "/")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return true
}

func waitPanel(port string, d time.Duration) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
		if answers(port) {
			return true
		}
	}
	return false
}

func quiet(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Run()
}

// --- Процессы ---

type process struct {
	pid  uint32
	path string
}

func processes() []process {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	var list []process
	e := windows.ProcessEntry32{}
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, e.ProcessID)
		if err != nil {
			continue
		}
		buf := make([]uint16, 1024)
		n := uint32(len(buf))
		if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) == nil {
			list = append(list, process{e.ProcessID, windows.UTF16ToString(buf[:n])})
		}
		windows.CloseHandle(h)
	}
	return list
}

// findServer — папка запущенного easylock.exe, поставленного по-старому (просто файлом).
func findServer() string {
	self, _ := os.Executable()
	for _, p := range processes() {
		if strings.EqualFold(filepath.Base(p.path), "easylock.exe") && !strings.EqualFold(p.path, self) {
			return filepath.Dir(p.path)
		}
	}
	return ""
}

// stopServer завершает всё, что запущено из прежней папки, и возвращает путь к самому серверу.
func stopServer(dir string) string {
	prefix := strings.ToLower(filepath.Clean(dir)) + `\`
	exe := ""
	for try := 0; try < 10; try++ {
		found := false
		for _, p := range processes() {
			if !strings.HasPrefix(strings.ToLower(p.path), prefix) {
				continue
			}
			found = true
			if filepath.Dir(strings.ToLower(p.path))+`\` == prefix {
				exe = p.path
			}
			if h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, p.pid); err == nil {
				windows.TerminateProcess(h, 0)
				windows.CloseHandle(h)
			}
		}
		if !found {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	return exe
}

func writeUTF16(path, text string) error {
	b := []byte{0xff, 0xfe}
	for _, u := range utf16.Encode([]rune(text)) {
		b = append(b, byte(u), byte(u>>8))
	}
	return os.WriteFile(path, b, 0600)
}
