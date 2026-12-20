package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"easy_lock/vxpkg"
)

// testKey подменяет ключ обновлений на время теста.
func testKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
	old := vxpkg.PublicPEM
	vxpkg.PublicPEM = pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	t.Cleanup(func() { vxpkg.PublicPEM = old })
	return k
}

func makePkg(t *testing.T, k *rsa.PrivateKey, kind, ver string, payload string) []byte {
	t.Helper()
	p := filepath.Join(t.TempDir(), "p.vxu")
	if err := vxpkg.Write(p, kind, ver, []byte(payload), k); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	return b
}

func (e *env) raw(method, path string, body []byte, hdr map[string]string) (int, string) {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if hdr == nil {
		req.AddCookie(e.cookie)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func TestPublicKeysMatch(t *testing.T) {
	cs, err := os.ReadFile("client/Club.Core/update-pub.pem")
	if err != nil || !bytes.Equal(cs, vxpkg.PublicPEM) {
		t.Fatal("ключ обновлений в лаунчере и на сервере разный", err)
	}
}

func TestPackageSignature(t *testing.T) {
	k := testKey(t)
	good := makePkg(t, k, "launcher", "1.2.0", "payload-bytes")
	check := func(b []byte) error {
		p := filepath.Join(t.TempDir(), "x.vxu")
		os.WriteFile(p, b, 0600)
		_, _, err := vxpkg.Open(p)
		return err
	}
	if err := check(good); err != nil {
		t.Fatal(err)
	}
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	for name, b := range map[string][]byte{
		"чужой ключ":           makePkg(t, other, "launcher", "1.2.0", "payload-bytes"),
		"подменено содержимое": bytes.Replace(good, []byte("payload"), []byte("Payload"), 1),
		"подменена версия":     bytes.Replace(good, []byte("1.2.0"), []byte("9.2.0"), 1),
		"обрезан":              good[:len(good)-3],
		"дописан":              append(append([]byte{}, good...), 'x'),
		"не пакет":             []byte("hello"),
		"пустой":               {},
	} {
		if check(b) == nil {
			t.Error("принят:", name)
		}
	}
	for _, c := range []struct {
		a, b string
		want bool
	}{{"1.10.0", "1.9.9", true}, {"1.2.0", "1.2.0", false}, {"1.2.0", "", true}, {"1.1.9", "1.2.0", false}, {"", "1.0.0", false}} {
		if vxpkg.Newer(c.a, c.b) != c.want {
			t.Error(c)
		}
	}
}

func TestLauncherRollout(t *testing.T) {
	e := newEnv(t)
	k := testKey(t)
	pc := itoa(e.pc)
	upd := "/agent/update/" + pc
	offer := func(has string) string {
		t.Helper()
		c, r := e.do("GET", upd+"?v="+has, nil, true)
		if c != 200 {
			t.Fatal(c, r)
		}
		return r["version"].(string)
	}
	state := func() string {
		t.Helper()
		return e.ok("GET", "/api/updates", nil)["pcs"].([]any)[0].(M)["state"].(string)
	}
	agent := map[string]string{"X-PC-Token": e.token, "X-Vexel-Version": "1.1.0"}
	e.raw("GET", "/agent/status/"+pc, nil, agent)

	if c, b := e.raw("POST", "/api/updates", []byte("мусор"), nil); c != 400 {
		t.Fatal(c, b)
	}
	if c, _ := e.raw("POST", "/api/updates", nil, map[string]string{"X-PC-Token": e.token}); c != 401 {
		t.Fatal("загрузка без входа", c)
	}
	if c, _ := e.raw("POST", "/api/updates", makePkg(t, k, "server-plan9-mips", "9.0.0", "x"), nil); c != 400 {
		t.Fatal("принят пакет для чужой системы", c)
	}
	e.fails(409, "POST", "/api/updates/launcher", M{"all": true})
	body := makePkg(t, k, "launcher", "1.2.0", "zip")
	if c, b := e.raw("POST", "/api/updates", body, nil); c != 200 {
		t.Fatal(c, b)
	}
	// загрузка сама ничего не раздаёт
	if offer("1.1.0") != "" || state() != "off" {
		t.Fatal("раздаётся без разрешения", state())
	}
	if c, _ := e.raw("GET", upd+"/file?v=1.1.0", nil, agent); c != 409 {
		t.Fatal("файл отдан без разрешения", c)
	}
	e.ok("POST", "/api/updates/launcher", M{"pc_id": e.pc})
	if offer("1.1.0") != "1.2.0" || offer("1.2.0") != "" || offer("1.3.0") != "" {
		t.Fatal("предложение неверно")
	}
	// идёт сеанс — не трогаем
	sid := e.start(M{"minutes": 60, "amount": 100})
	if offer("1.1.0") != "" || state() != "busy" {
		t.Fatal("обновление во время игры", state())
	}
	e.ok("POST", "/api/sessions/"+itoa(sid)+"/stop", M{})
	// администратор открыл рабочий стол
	e.agentOK("POST", "/api/agent/shell", M{"pc_id": e.pc, "shell_ok": false})
	if offer("1.1.0") != "" {
		t.Fatal("обновление при открытом рабочем столе")
	}
	e.agentOK("POST", "/api/agent/shell", M{"pc_id": e.pc, "shell_ok": true})
	if c, b := e.raw("GET", upd+"/file?v=1.1.0", nil, agent); c != 200 || b != string(body) {
		t.Fatal(c, len(b))
	}
	if state() != "installing" {
		t.Fatal(state())
	}
	// не установилось — повторяем только по кнопке
	e.agentOK("POST", upd+"/result", M{"version": "1.2.0", "error": "лаунчер не запустился"})
	if offer("1.1.0") != "" || state() != "error" {
		t.Fatal("повторяет сам", state())
	}
	e.ok("POST", "/api/updates/launcher", M{"all": true})
	if offer("1.1.0") != "1.2.0" {
		t.Fatal("«Повторить» не сработало")
	}
	// новый пакет прежнее разрешение не наследует
	if c, b := e.raw("POST", "/api/updates", makePkg(t, k, "launcher", "1.3.0", "zip3"), nil); c != 200 {
		t.Fatal(c, b)
	}
	if offer("1.1.0") != "" {
		t.Fatal("1.3.0 раздаётся по разрешению для 1.2.0")
	}
	e.ok("POST", "/api/updates/launcher", M{"all": true})
	e.ok("POST", "/api/updates/launcher", M{"stop": true})
	if offer("1.1.0") != "" {
		t.Fatal("раздача не остановилась")
	}
	// общий образ не обновляем
	e.ok("POST", "/api/updates/launcher", M{"all": true})
	agent["X-Vexel-Image"] = "1"
	e.raw("GET", "/agent/status/"+pc, nil, agent)
	if offer("1.1.0") != "" || state() != "image" {
		t.Fatal("обновляет общий образ", state())
	}
	agent["X-Vexel-Image"] = ""
	agent["X-Vexel-Version"] = "1.3.0"
	e.raw("GET", "/agent/status/"+pc, nil, agent)
	if state() != "current" {
		t.Fatal(state())
	}
}

func TestServerUpdateNeedsSupervisor(t *testing.T) {
	e := newEnv(t)
	k := testKey(t)
	if c, _ := e.raw("POST", "/api/updates", makePkg(t, k, serverKind(), version, "same"), nil); c != 409 {
		t.Fatal("принята та же версия", c)
	}
	if c, b := e.raw("POST", "/api/updates", makePkg(t, k, serverKind(), "99.0.0", "bin"), nil); c != 200 {
		t.Fatal(c, b)
	}
	if v := e.ok("GET", "/api/updates", nil)["server"]; v != "99.0.0" {
		t.Fatal(v)
	}
	t.Setenv(envRun, "")
	e.fails(409, "POST", "/api/updates/server", nil)
	e.fails(409, "POST", "/api/updates/server/rollback", nil)
}

func TestPickServer(t *testing.T) {
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "t.db"))
	k := testKey(t)
	os.MkdirAll(updatesDir(), 0700)
	if b := pickServer("self"); b.bin != "self" || b.pkg != "" {
		t.Fatal(b)
	}
	put := func(name string, b []byte) { os.WriteFile(filepath.Join(updatesDir(), name), b, 0600) }
	put("server-99.1.0.vxu", makePkg(t, k, serverKind(), "99.1.0", "new"))
	put("server-99.0.0.vxu", makePkg(t, k, serverKind(), "99.0.0", "old"))
	put("server-99.9.0.vxu", makePkg(t, k, "launcher", "99.9.0", "wrong"))
	put("server-99.8.0.vxu", append(makePkg(t, k, serverKind(), "99.8.0", "broken"), 'x'))
	put("server-0.0.1.vxu", makePkg(t, k, serverKind(), "0.0.1", "ancient"))
	b := pickServer("self")
	if got, _ := os.ReadFile(b.bin); b.version != "99.1.0" || string(got) != "new" {
		t.Fatal(b)
	}
	os.Rename(b.pkg, b.pkg+badSuffix)
	if b := pickServer("self"); b.version != "99.0.0" {
		t.Fatal(b)
	}
}
