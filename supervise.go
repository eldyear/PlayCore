package main

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"syscall"
	"time"

	"easy_lock/vxpkg"
)

// Сторож сервера. Программа запускает саму себя вторым процессом и следит за ним — так сервер обновляется
// из панели и в Docker, и на Windows: исходный файл не меняется, новая версия лежит в data/updates.
//
// Запускается самая новая проверенная версия. Если она не ответила на /api/health за две минуты или упала
// раньше, пакет помечается негодным (.bad) и запускается предыдущая. База при этом не откатывается:
// миграции только добавляют столбцы, а копия «до обновления» лежит в data/backups.

const (
	envRun     = "VEXEL_RUN"     // метка запуска: есть — мы рабочий процесс под сторожем
	envHome    = "VEXEL_HOME"    // папка исходного файла: от неё считаются data и .env
	envPackage = "VEXEL_PACKAGE" // пакет, из которого запущена эта версия

	restartCode = 75
	badSuffix   = ".bad"
	runHeader   = "X-Vexel-Run"
)

var (
	healthTimeout = 2 * time.Minute
	healthEvery   = 500 * time.Millisecond
)

func supervised() bool { return os.Getenv(envRun) != "" }

// exeDir — папка, где установлен Vexel, даже если запущена обновлённая версия из data/updates.
func exeDir() (string, error) {
	if h := os.Getenv(envHome); h != "" {
		return h, nil
	}
	exe, err := os.Executable()
	return filepath.Dir(exe), err
}

func appliedPkg(ver string) string { return filepath.Join(updatesDir(), "server-"+ver+".vxu") }

func serverErrorPath() string { return filepath.Join(updatesDir(), "server-error.txt") }
func clearServerError()       { os.Remove(serverErrorPath()) }
func readServerError() string {
	b, _ := os.ReadFile(serverErrorPath())
	return string(b)
}

// requestRestart завершает рабочий процесс; сторож запустит подходящую версию.
func requestRestart() {
	time.Sleep(700 * time.Millisecond) // ответ должен дойти до панели
	moneyMu.Lock()                     // не обрывать начатую денежную операцию
	log.Printf("перезапуск по запросу панели")
	os.Exit(restartCode)
}

type serverBuild struct {
	bin, pkg, version string // pkg пуст — исходный файл
}

// pickServer — самая новая годная версия: из data/updates или сам исходный файл.
func pickServer(self string) serverBuild {
	best := serverBuild{bin: self, version: version}
	files, _ := filepath.Glob(filepath.Join(updatesDir(), "server-*.vxu"))
	type cand struct {
		path string
		h    vxpkg.Header
		off  int64
	}
	var list []cand
	for _, f := range files {
		h, off, err := vxpkg.Open(f)
		if err != nil {
			log.Printf("обновление %s пропущено: %v", filepath.Base(f), err)
			continue
		}
		if h.Kind == serverKind() && vxpkg.Newer(h.Version, version) {
			list = append(list, cand{f, h, off})
		}
	}
	sort.Slice(list, func(i, j int) bool { return vxpkg.Newer(list[i].h.Version, list[j].h.Version) })
	for i, c := range list {
		if i >= 3 { // хватит двух прежних версий
			os.Remove(c.path)
			continue
		}
		if best.pkg != "" {
			continue
		}
		bin, err := extractServer(c.path, c.off, c.h)
		if err != nil {
			log.Printf("обновление %s не распаковано: %v", c.h.Version, err)
			continue
		}
		best = serverBuild{bin, c.path, c.h.Version}
	}
	// распакованные файлы прежних версий не нужны: при откате распакуем снова
	bins, _ := filepath.Glob(filepath.Join(updatesDir(), "vexel-server-*"))
	for _, f := range bins {
		if f != best.bin {
			os.Remove(f)
		}
	}
	return best
}

// extractServer каждый раз распаковывает заново из проверенного пакета.
func extractServer(pkg string, off int64, h vxpkg.Header) (string, error) {
	name := "vexel-server-" + h.Version
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin := filepath.Join(filepath.Dir(pkg), name)
	in, err := os.Open(pkg)
	if err != nil {
		return "", err
	}
	defer in.Close()
	if _, err := in.Seek(off, io.SeekStart); err != nil {
		return "", err
	}
	os.Remove(bin)
	out, err := os.OpenFile(bin, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(out, in)
	return bin, errors.Join(err, out.Close())
}

// supervise не возвращается, пока сервер должен работать; результат — код выхода программы.
func supervise() int {
	runtime.LockOSThread() // на Linux рабочий процесс завершается вместе с этим потоком (Pdeathsig)
	self, err := os.Executable()
	if err != nil {
		log.Printf("сторож: %v", err)
		return 1
	}
	home, _ := exeDir()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	for {
		b := pickServer(self)
		code, healthy, stopped := runServer(b, home, stop)
		switch {
		case stopped:
			return 0
		case code == restartCode:
			continue
		case code == 0:
			return 0 // «Выход» в трее
		case b.pkg != "" && !healthy:
			os.Rename(b.pkg, b.pkg+badSuffix)
			prev := pickServer(self).version
			msg := "Версия " + b.version + " не запустилась, работает прежняя " + prev + ". Подробности — в журнале сервера."
			log.Print(msg)
			os.WriteFile(serverErrorPath(), []byte(msg), 0600)
			continue
		case runtime.GOOS != "windows":
			return code // Docker или systemd запустят снова
		}
		log.Printf("сервер завершился с кодом %d, перезапуск", code)
		time.Sleep(3 * time.Second)
	}
}

// runServer ведёт рабочий процесс до его завершения. healthy — сервер успел ответить на проверку.
func runServer(b serverBuild, home string, stop <-chan os.Signal) (code int, healthy, stopped bool) {
	run := randomToken()[:16]
	cmd := exec.Command(b.bin)
	cmd.Dir, _ = os.Getwd()
	cmd.Env = append(os.Environ(), envRun+"="+run, envHome+"="+home, envPackage+"="+b.pkg)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	dieWithParent(cmd)
	if err := cmd.Start(); err != nil {
		log.Printf("версия %s не запускается: %v", b.version, err)
		return 1, false, false
	}
	done := make(chan int, 1)
	go func() {
		cmd.Wait()
		done <- cmd.ProcessState.ExitCode()
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	okCh := make(chan struct{}, 1)
	go waitHealthy(ctx, run, okCh)
	// исходную версию не снимаем: откатываться с неё некуда
	var late <-chan time.Time
	if b.pkg != "" {
		t := time.NewTimer(healthTimeout)
		defer t.Stop()
		late = t.C
	}
	for {
		select {
		case code = <-done:
			return code, healthy, stopped
		case <-okCh:
			healthy, late = true, nil
		case <-late:
			log.Printf("версия %s не ответила за %v", b.version, healthTimeout)
			cmd.Process.Kill()
			<-done
			return 1, false, false
		case <-stop:
			stopped = true
			if cmd.Process.Signal(syscall.SIGTERM) != nil {
				cmd.Process.Kill()
			}
		}
	}
}

// waitHealthy спрашивает /api/health, пока не ответит именно наш процесс (метка запуска в заголовке).
func waitHealthy(ctx context.Context, run string, ok chan<- struct{}) {
	scheme := "http"
	if os.Getenv("TLS_CERT") != "" && os.Getenv("TLS_KEY") != "" {
		scheme = "https"
	}
	// обращение к себе же: имя в сертификате не совпадёт с 127.0.0.1
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DisableKeepAlives: true}}
	for ctx.Err() == nil {
		if resp, err := client.Get(scheme + "://127.0.0.1:" + getPort() + "/api/health"); err == nil {
			good := resp.StatusCode == 200 && resp.Header.Get(runHeader) == run
			resp.Body.Close()
			if good {
				ok <- struct{}{}
				return
			}
		}
		time.Sleep(healthEvery)
	}
}
