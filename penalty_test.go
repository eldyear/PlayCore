package main

import (
	"fmt"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPenaltyPrepaid(t *testing.T) {
	e := newEnv(t)
	id := e.start(M{"minutes": 60, "method": "cash"})
	played(id, 20)
	r := e.ok("POST", "/api/sessions/"+itoa(id)+"/penalty", M{"minutes": 10, "reason": "Мат в чате"})
	e.eq("отнято", r["seconds"], 600)
	s, _ := loadSession(db, id)
	if left := s.RemainingSeconds; left < 29*60 || left > 30*60 {
		t.Fatalf("осталось %d, нужно 30 мин", left)
	}
	var msg string
	db.QueryRow("SELECT message FROM pc_messages WHERE pc_id = ?", e.pc).Scan(&msg)
	if !strings.Contains(msg, "−10 мин") || !strings.Contains(msg, "Мат в чате") {
		t.Fatal("игрок не увидит штраф:", msg)
	}
	// штраф больше остатка забирает только остаток
	e.eq("больше остатка", e.ok("POST", "/api/sessions/"+itoa(id)+"/penalty", M{"minutes": 100})["seconds"], float64(s.RemainingSeconds))
	// деньги за отнятое время не возвращаются
	e.eq("возврат", e.ok("POST", "/api/sessions/"+itoa(id)+"/stop", nil)["refund"], 0)
	e.fails(400, "POST", "/api/sessions/"+itoa(id)+"/penalty", M{"minutes": 5})
}

func TestPenaltyOpenAndBalance(t *testing.T) {
	e := newEnv(t)
	id := e.start(M{"tariff_id": e.tariff(M{"name": "Открытый", "kind": "open", "price_per_hour": 60})})
	played(id, 30)
	e.eq("к оплате добавлено", e.ok("POST", "/api/sessions/"+itoa(id)+"/penalty", M{"minutes": 15})["amount"], 15)
	e.eq("к оплате", e.ok("POST", "/api/sessions/"+itoa(id)+"/stop", nil)["due"], 45)

	e2 := newEnv(t)
	e2.client("Иван", 60)
	e2.agentOK("POST", "/api/agent/client-login", M{"pc_id": e2.pc, "login": "иван", "password": "123"})
	s, _ := activeSessionOnPC(db, e2.pc)
	e2.ok("POST", "/api/sessions/"+itoa(s.ID)+"/penalty", M{"minutes": 10})
	s, _ = activeSessionOnPC(db, e2.pc)
	e2.eq("с баланса времени меньше", float64(s.TotalSeconds), 50*60)
}

func TestPenaltyBadMinutes(t *testing.T) {
	e := newEnv(t)
	id := e.start(M{"minutes": 60})
	e.fails(400, "POST", "/api/sessions/"+itoa(id)+"/penalty", M{"minutes": 0})
	e.fails(400, "POST", "/api/sessions/"+itoa(id)+"/penalty", M{"minutes": -5})
}

func TestCSVColumns(t *testing.T) {
	e := newEnv(t)
	id := e.start(M{"minutes": 60})
	played(id, 65)
	e.ok("POST", "/api/sessions/"+itoa(id)+"/stop", nil)
	get := func(q string) string {
		req := httptest.NewRequest("GET", "/api/reports/export.csv?"+q, nil)
		req.AddCookie(e.cookie)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, req)
		return strings.TrimPrefix(w.Body.String(), "\xEF\xBB\xBF")
	}
	if got := get("what=sessions&cols=pc,played"); got != "Сыграно (ч:мм);ПК\n1:00;PC1\n" {
		t.Fatalf("%q", got)
	}
	if got := get("cols=amount,kind"); !strings.HasPrefix(got, "Операция;Сумма\n") || !strings.Contains(got, "Пополнение времени;60.00") {
		t.Fatalf("%q", got)
	}
	if got := get("what=sessions&cols=nonsense"); !strings.HasPrefix(got, "Начало;Закрыт;Сыграно") {
		t.Fatalf("неизвестные колонки — все: %q", got)
	}
}

func TestSessionHistoryFilters(t *testing.T) {
	e := newEnv(t)
	id := e.start(M{"minutes": 30})
	e.ok("POST", "/api/sessions/"+itoa(id)+"/stop", nil)
	if n := len(e.ok("GET", "/api/sessions/history?pc_id="+itoa(e.pc), nil)["sessions"].([]any)); n != 1 {
		t.Fatal("свой ПК", n)
	}
	if n := len(e.ok("GET", "/api/sessions/history?pc_id="+itoa(e.pc+100), nil)["sessions"].([]any)); n != 0 {
		t.Fatal("чужой ПК", n)
	}
}

func TestWakeTargets(t *testing.T) {
	_, n, _ := net.ParseCIDR("192.168.1.20/24")
	n.IP = net.ParseIP("192.168.1.20")
	if b := directedBroadcast(n); b.String() != "192.168.1.255" {
		t.Fatal(b)
	}
	_, n2, _ := net.ParseCIDR("8.8.8.0/24")
	if directedBroadcast(n2) != nil {
		t.Fatal("в интернет не шлём")
	}
	p := wolPacket([6]byte{1, 2, 3, 4, 5, 6})
	if len(p) != 102 || p[5] != 0xFF || p[6] != 1 || p[101] != 6 {
		t.Fatal(p)
	}
}

func TestHardwareFillsMAC(t *testing.T) {
	e := newEnv(t)
	e.agentOK("POST", "/api/agent/hardware", M{"pc_id": e.pc, "cpu": "x", "mac": "aa:bb:cc:dd:ee:01"})
	var mac string
	db.QueryRow("SELECT mac FROM pcs WHERE id = ?", e.pc).Scan(&mac)
	if mac != "AA:BB:CC:DD:EE:01" {
		t.Fatal(mac)
	}
	db.Exec("UPDATE pcs SET mac = '11:22:33:44:55:66' WHERE id = ?", e.pc)
	e.agentOK("POST", "/api/agent/hardware", M{"pc_id": e.pc, "cpu": "x", "mac": "aa:bb:cc:dd:ee:01"})
	db.QueryRow("SELECT mac FROM pcs WHERE id = ?", e.pc).Scan(&mac)
	if mac != "11:22:33:44:55:66" {
		t.Fatal("вписанный вручную MAC перезаписан", mac)
	}
}

func TestHardwareWindowsState(t *testing.T) {
	e := newEnv(t)
	e.agentOK("POST", "/api/agent/hardware", M{"pc_id": e.pc, "cpu": "x",
		"windows": M{"checked_at": 1, "issues": []string{"стоит стандартный драйвер"}, "reboot": true, "ip": "192.168.0.101", "dhcp": false}})
	// без поля windows (старый лаунчер) прежнее состояние не стирается
	e.agentOK("POST", "/api/agent/hardware", M{"pc_id": e.pc, "cpu": "x"})
	other := int64(e.ok("POST", "/api/pcs", M{"name": "PC-B"})["id"].(float64))
	db.Exec(`UPDATE pcs SET win_state = '{"ip":"192.168.0.101"}' WHERE id = ?`, other)

	pcs := e.ok("GET", "/api/pcs", nil)["pcs"].([]any)
	found := 0
	for _, x := range pcs {
		p := x.(M)
		w, _ := p["windows"].(M)
		if w == nil {
			continue
		}
		issues := fmt.Sprint(w["issues"])
		if !strings.Contains(issues, "такой же, как у") {
			t.Fatal("нет предупреждения об одинаковом адресе", p["name"], issues)
		}
		if int64(p["id"].(float64)) == e.pc && (w["reboot"] != true || !strings.Contains(issues, "стандартный драйвер")) {
			t.Fatal("состояние потеряно", w)
		}
		found++
	}
	if found != 2 {
		t.Fatal("ожидалось два ПК с состоянием Windows", found)
	}
}

func TestWindowsTuneSwitch(t *testing.T) {
	e := newEnv(t)
	tune := func() any {
		t.Helper()
		_, r := e.do("GET", "/agent/update/"+itoa(e.pc)+"?v=1.2.4", nil, true)
		return r["win_tune"]
	}
	if tune() != "" {
		t.Fatal("по умолчанию — как при установке", tune())
	}
	e.ok("POST", "/api/pcs/"+itoa(e.pc)+"/windows-tune", M{"tune": false})
	if tune() != "off" {
		t.Fatal(tune())
	}
	e.ok("POST", "/api/pcs/"+itoa(e.pc)+"/windows-tune", M{"tune": true})
	if tune() != "on" {
		t.Fatal(tune())
	}
	e.fails(400, "POST", "/api/pcs/"+itoa(e.pc)+"/windows-tune", M{})
	for _, x := range e.ok("GET", "/api/pcs", nil)["pcs"].([]any) {
		if p := x.(M); int64(p["id"].(float64)) == e.pc && p["win_tune"] != "on" {
			t.Fatal("в списке ПК нет переключателя", p["win_tune"])
		}
	}
}
