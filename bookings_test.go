package main

import (
	"strings"
	"testing"
)

func (e *env) book(b M) int64 {
	b["pc_id"] = e.pc
	return int64(e.ok("POST", "/api/bookings", b)["id"].(float64))
}

func bookingStatus(id int64) (string, float64) {
	var s string
	var p float64
	db.QueryRow("SELECT status, prepaid FROM bookings WHERE id = ?", id).Scan(&s, &p)
	return s, p
}

func TestBookingPrepayCashThenArrive(t *testing.T) {
	e := newEnv(t)
	c := e.client("Айбек", 0)
	now := nowUnix()
	id := e.book(M{"client_id": c, "start_at": now + 3600, "end_at": now + 7200, "prepay": 100, "prepay_method": "cash"})
	if _, p := bookingStatus(id); p != 100 {
		t.Fatalf("предоплата %v", p)
	}
	e.eq("в выручке", e.totals()["total_sales"], 100)
	e.eq("на балансе пока ничего", e.balance(c), 0)
	// гостю предоплату не взять
	e.fails(400, "POST", "/api/bookings", M{"pc_id": e.pc, "client": "Гость", "start_at": now + 9000, "end_at": now + 9900, "prepay": 50, "prepay_method": "cash"})

	e.ok("POST", "/api/bookings/"+itoa(id)+"/arrive", nil)
	e.eq("предоплата на балансе", e.balance(c), 100)
	if s, p := bookingStatus(id); s != "done" || p != 0 {
		t.Fatalf("бронь %s %v", s, p)
	}
	e.eq("выручка не задвоилась", e.totals()["total_sales"], 100)
}

func TestBookingCancelReturnsBalancePrepay(t *testing.T) {
	e := newEnv(t)
	c := e.client("Бек", 200)
	before := e.totals()["total_sales"]
	now := nowUnix()
	id := e.book(M{"client_id": c, "start_at": now + 3600, "end_at": now + 7200, "prepay": 150, "prepay_method": "balance"})
	e.eq("списано с баланса", e.balance(c), 50)
	e.eq("не выручка", e.totals()["total_sales"], before.(float64))
	e.ok("POST", "/api/bookings/"+itoa(id)+"/cancel", nil)
	e.eq("вернулось", e.balance(c), 200)
	if s, _ := bookingStatus(id); s != "cancelled" {
		t.Fatal(s)
	}
	e.fails(400, "POST", "/api/bookings/"+itoa(id)+"/cancel", nil)
	// удаление брони с предоплатой тоже возвращает деньги
	id = e.book(M{"client_id": c, "start_at": now + 3600, "end_at": now + 7200, "prepay": 80, "prepay_method": "balance"})
	e.ok("DELETE", "/api/bookings/"+itoa(id), nil)
	e.eq("после удаления", e.balance(c), 200)
}

func TestBookingHoldsPC(t *testing.T) {
	e := newEnv(t)
	owner := e.client("Мээрим", 100)
	other := e.client("Тимур", 100)
	now := nowUnix()
	id := e.book(M{"client_id": owner, "start_at": now + 600, "end_at": now + 4200, "prepay": 60, "prepay_method": "balance"})

	st := e.agentOK("GET", "/agent/status/"+itoa(e.pc), nil)
	b, ok := st["booking"].(M)
	if !ok || b["client"] != "Мээрим" || int64(b["start_at"].(float64)) != now+600 {
		t.Fatalf("лаунчер не знает о брони: %v", st["booking"])
	}
	code, r := e.do("POST", "/api/agent/client-login", M{"pc_id": e.pc, "login": "Тимур", "password": "123"}, true)
	if code != 409 || !strings.Contains(r["error"].(string), "забронирован") {
		t.Fatalf("чужой клиент вошёл: %d %v", code, r)
	}
	_ = other
	// владелец брони входит сам: бронь исполнена, предоплата на балансе
	e.agentOK("POST", "/api/agent/client-login", M{"pc_id": e.pc, "login": "Мээрим", "password": "123"})
	if s, _ := bookingStatus(id); s != "done" {
		t.Fatal("бронь не исполнена:", s)
	}
	e.eq("баланс", e.balance(owner), 100)
}

func TestBookingFarAheadDoesNotHold(t *testing.T) {
	e := newEnv(t)
	e.client("Тимур", 100)
	now := nowUnix()
	e.book(M{"client": "Гость", "phone": "0555", "start_at": now + 3*3600, "end_at": now + 4*3600})
	if st := e.agentOK("GET", "/agent/status/"+itoa(e.pc), nil); st["booking"] != nil {
		t.Fatal("ПК удерживается за 3 часа")
	}
	e.agentOK("POST", "/api/agent/client-login", M{"pc_id": e.pc, "login": "Тимур", "password": "123"})
}

func TestBookingNoShow(t *testing.T) {
	e := newEnv(t)
	c := e.client("Санжар", 100)
	now := nowUnix()
	id := e.book(M{"client_id": c, "start_at": now - 25*60, "end_at": now + 3600, "prepay": 50, "prepay_method": "balance"})
	tickBookings()
	if s, p := bookingStatus(id); s != "noshow" || p != 0 {
		t.Fatalf("неявка: %s %v", s, p)
	}
	e.eq("предоплата осталась клубу", e.balance(c), 50)

	e.ok("PUT", "/api/settings", M{"booking_noshow_mode": "refund"})
	id = e.book(M{"client_id": c, "start_at": now - 25*60, "end_at": now + 3600, "prepay": 50, "prepay_method": "balance"})
	tickBookings()
	e.eq("с возвратом", e.balance(c), 50)

	// плата за неявку 20 сом, остальное на баланс
	e.ok("PUT", "/api/settings", M{"booking_noshow_mode": "fee", "booking_noshow_fee": 20})
	fee := e.book(M{"client_id": c, "start_at": now - 25*60, "end_at": now + 3600, "prepay": 50, "prepay_method": "balance"})
	tickBookings()
	e.eq("за вычетом платы", e.balance(c), 30)
	if s, p := bookingStatus(fee); s != "noshow" || p != 0 {
		t.Fatalf("бронь с платой: %s %v", s, p)
	}
	// плата больше предоплаты — клубу всё
	small := e.book(M{"client_id": c, "start_at": now - 25*60, "end_at": now + 3600, "prepay": 10, "prepay_method": "balance"})
	tickBookings()
	e.eq("плата больше предоплаты", e.balance(c), 20)
	_ = small
	if s, _ := bookingStatus(id); s != "noshow" {
		t.Fatal(s)
	}
	// ещё не вышло время неявки
	id = e.book(M{"client": "Гость", "start_at": now - 5*60, "end_at": now + 3600})
	tickBookings()
	if s, _ := bookingStatus(id); s != "active" {
		t.Fatal("снята раньше времени:", s)
	}
}

func TestAdminSeatingBookedClientUsesPrepay(t *testing.T) {
	e := newEnv(t)
	c := e.client("Данияр", 0)
	now := nowUnix()
	id := e.book(M{"client_id": c, "start_at": now + 300, "end_at": now + 3900, "prepay": 60, "prepay_method": "card"})
	e.start(M{"client_id": c, "minutes": 60, "method": "balance"})
	e.eq("оплачено предоплатой", e.balance(c), 0)
	if s, _ := bookingStatus(id); s != "done" {
		t.Fatal(s)
	}
}
