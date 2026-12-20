package main

import (
	"strings"
	"testing"
)

func TestConsolePairing(t *testing.T) {
	e := newEnv(t)
	ps := int64(e.ok("POST", "/api/pcs", M{"name": "PS-1", "kind": "console"})["id"].(float64))
	// ТВ показывает код и ждёт
	if c, _ := e.do("POST", "/api/agent/pair/start", M{"code": "12ab", "device": "Sony"}, false); c != 400 {
		t.Fatal("плохой код принят")
	}
	e.ok("POST", "/api/agent/pair/start", M{"code": "123456", "device": "Sony KD-55"})
	if r := e.ok("GET", "/api/agent/pair/123456", nil); r["pending"] != true {
		t.Fatal(r)
	}
	w := e.ok("GET", "/api/pair/waiting", nil)["waiting"].([]any)
	if len(w) != 1 || w[0].(M)["device"] != "Sony KD-55" {
		t.Fatal(w)
	}
	e.fails(400, "POST", "/api/pcs/"+itoa(ps)+"/pair", M{"code": "123456", "password": "123"})
	e.fails(404, "POST", "/api/pcs/"+itoa(ps)+"/pair", M{"code": "999999", "password": "secret1"})
	e.ok("POST", "/api/pcs/"+itoa(ps)+"/pair", M{"code": "123 456", "password": "secret1"})

	r := e.ok("GET", "/api/agent/pair/123456", nil)
	tok := r["token"].(string)
	if int64(r["pc_id"].(float64)) != ps || !strings.HasPrefix(r["exit_hash"].(string), "pbkdf2-sha256$120000$") {
		t.Fatal(r)
	}
	e.fails(404, "GET", "/api/agent/pair/123456", nil) // токен отдаётся один раз

	// ТВ работает с полученным токеном
	e.token = tok
	st := e.agentOK("GET", "/agent/status/"+itoa(ps), nil)
	if st["pc_name"] != "PS-1" || st["locked"] != true {
		t.Fatal(st)
	}
	if st["exit_hash"] != r["exit_hash"] {
		t.Fatal("ТВ не получает хеш пароля выхода в статусе")
	}
	// забыли пароль — задаём новый из панели, ТВ видит новый хеш
	e.token = ""
	e.fails(400, "POST", "/api/pcs/"+itoa(ps)+"/exit-password", M{"password": "123"})
	e.ok("POST", "/api/pcs/"+itoa(ps)+"/exit-password", M{"password": "newpass1"})
	e.token = tok
	if st2 := e.agentOK("GET", "/agent/status/"+itoa(ps), nil); st2["exit_hash"] == r["exit_hash"] || st2["exit_hash"] == "" {
		t.Fatal("хеш не сменился", st2["exit_hash"])
	}
	for _, p := range e.ok("GET", "/api/pcs", nil)["pcs"].([]any) {
		if pm := p.(M); pm["name"] == "PS-1" && pm["kind"] != "console" {
			t.Fatal(pm)
		}
	}
}

func TestPCPairing(t *testing.T) {
	e := newEnv(t)
	pc := "/api/pcs/" + itoa(e.pc)
	ps := int64(e.ok("POST", "/api/pcs", M{"name": "PS-1", "kind": "console"})["id"].(float64))
	if r := e.ok("POST", "/api/agent/pair/start", M{"code": "111222", "device": "DESKTOP-1", "kind": "pc"}); r["kind"] != "pc" {
		t.Fatal("мастер не узнает, что сервер умеет привязывать ПК", r)
	}
	e.fails(409, "POST", "/api/agent/pair/start", M{"code": "111222", "device": "DESKTOP-1"}) // тот же код у ТВ
	if w := e.ok("GET", "/api/pair/waiting", nil)["waiting"].([]any); len(w) != 1 || w[0].(M)["kind"] != "pc" {
		t.Fatal(w)
	}
	e.fails(400, "POST", "/api/pcs/"+itoa(ps)+"/pair", M{"code": "111222"}) // консоль не превращаем в ПК
	e.ok("POST", pc+"/pair", M{"code": "111222"})                           // пароль задаётся на самом ПК
	r := e.ok("GET", "/api/agent/pair/111222", nil)
	if int64(r["pc_id"].(float64)) != e.pc || r["pc_name"] != "PC1" || r["token"] == "" {
		t.Fatal(r)
	}
	if c, _ := e.do("GET", "/agent/status/"+itoa(e.pc), nil, true); c != 401 {
		t.Fatal("прежний токен ещё действует", c)
	}
	e.token = r["token"].(string)
	e.agentOK("GET", "/agent/status/"+itoa(e.pc), nil)
	for _, p := range e.ok("GET", "/api/pcs", nil)["pcs"].([]any) {
		if pm := p.(M); pm["name"] == "PC1" && pm["kind"] != "pc" {
			t.Fatal(pm)
		}
	}
}
