package main

import (
	"testing"
	"time"
)

func TestMacBinding(t *testing.T) {
	e := newEnv(t)
	macWait = map[string]*macWaiting{}
	fileToken, pc1 := e.token, "/api/pcs/"+itoa(e.pc)
	pc2 := int64(e.ok("POST", "/api/pcs", M{"name": "PC2"})["id"].(float64))
	ident := func(key string, macs ...string) (int, M) {
		return e.do("POST", "/api/agent/identify", M{"key": key, "macs": macs, "host": "DISKLESS"}, true)
	}
	const mac = "a4-a9-30-2e-38-ca"

	// ключа ещё нет — пустой ключ не подходит
	if c, _ := ident("", mac); c != 403 {
		t.Fatal("без ключа образа пустили", c)
	}
	key := e.ok("POST", "/api/mac/image-key", nil)["image_key"].(string)
	if c, _ := ident("wrong", mac); c != 403 {
		t.Fatal("чужой ключ принят", c)
	}
	if c, _ := ident(key, "00:00:00:00:00:00", "ff:ff:ff:ff:ff:ff"); c != 400 {
		t.Fatal("негодный MAC принят", c)
	}

	// новая машина ждёт и токена не получает, даже если MAC вписан для Wake-on-LAN
	e.ok("PUT", pc1, M{"mac": mac})
	if c, r := ident(key, mac); c != 200 || r["pending"] != true || r["token"] != nil || r["mac"] != "A4:A9:30:2E:38:CA" {
		t.Fatal(c, r)
	}
	if w := e.ok("GET", "/api/mac/waiting", nil)["waiting"].([]any); len(w) != 1 || w[0].(M)["host"] != "DISKLESS" {
		t.Fatal(w)
	}

	e.fails(400, "POST", pc1+"/mac-bind", M{"mac": "12"})
	e.ok("POST", pc1+"/mac-bind", M{"mac": mac})
	e.fails(409, "POST", "/api/pcs/"+itoa(pc2)+"/mac-bind", M{"mac": mac})
	if w := e.ok("GET", "/api/mac/waiting", nil)["waiting"].([]any); len(w) != 0 {
		t.Fatal(w)
	}

	status := func(tok string, id int64) int {
		e.token = tok
		c, _ := e.do("GET", "/agent/status/"+itoa(id), nil, true)
		return c
	}
	_, r := ident(key, mac)
	tok, _ := r["token"].(string)
	if tok == "" || int64(r["pc_id"].(float64)) != e.pc {
		t.Fatal(r)
	}
	if status(tok, e.pc) != 200 || status(fileToken, e.pc) != 200 {
		t.Fatal("оба режима должны работать")
	}
	if status(tok, pc2) != 401 || status("", e.pc) != 401 {
		t.Fatal("токен подошёл чужому ПК")
	}

	// две карты, привязанные к разным местам
	e.ok("POST", "/api/pcs/"+itoa(pc2)+"/mac-bind", M{"mac": "10:22:33:44:55:66"})
	if c, _ := ident(key, mac, "102233445566"); c != 409 {
		t.Fatal("неоднозначный ПК принят", c)
	}

	// новый ключ: старый образ не подключится, но работающие ПК не отваливаются
	e.ok("POST", "/api/mac/image-key", nil)
	if c, _ := ident(key, mac); c != 403 || status(tok, e.pc) != 200 {
		t.Fatal("смена ключа", c)
	}
	// отвязали: токен MAC не действует, файл — действует
	e.ok("DELETE", pc1+"/mac-bind", nil)
	if status(tok, e.pc) != 401 || status(fileToken, e.pc) != 200 {
		t.Fatal("отвязка")
	}

	// по MAC привязываются только компьютеры
	ps := int64(e.ok("POST", "/api/pcs", M{"name": "PS-1", "kind": "console"})["id"].(float64))
	e.fails(400, "POST", "/api/pcs/"+itoa(ps)+"/mac-bind", M{"mac": mac})

	// выключенная машина исчезает из ожидающих
	macWait["A0:00:00:00:00:01"] = &macWaiting{Seen: time.Now().Add(-2 * macWaitTTL)}
	if w := e.ok("GET", "/api/mac/waiting", nil)["waiting"].([]any); len(w) != 0 {
		t.Fatal(w)
	}
	e.cookie = nil
	for _, u := range [][2]string{{"GET", "/api/mac/waiting"}, {"POST", "/api/mac/image-key"}, {"POST", pc1 + "/mac-bind"}} {
		e.fails(401, u[0], u[1], nil)
	}
}
