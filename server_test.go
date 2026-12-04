package main

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// env — сервер на чистой базе: владелец вошёл, смена открыта, один ПК на связи.
type env struct {
	t      *testing.T
	h      http.Handler
	cookie *http.Cookie
	pc     int64
	token  string
}

type M = map[string]any

func newEnv(t *testing.T) *env {
	t.Helper()
	if dsn := os.Getenv("TEST_DATABASE_URL"); dsn != "" { // прогон тех же тестов на PostgreSQL
		t.Setenv("DB_DRIVER", "postgres")
		t.Setenv("DATABASE_URL", dsn)
	} else {
		t.Setenv("DB_DRIVER", "sqlite")
		t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "t.db"))
	}
	t.Setenv("AGENT_TOKEN", "")
	initDB()
	if db.driver == "postgres" {
		db.Exec("DROP SCHEMA public CASCADE")
		db.Exec("CREATE SCHEMA public")
		db.Close()
		initDB()
	}
	t.Cleanup(func() { db.Close() })
	loginLimiter = &limiter{fails: map[string]*failEntry{}}
	seedAdmin("root", "rootpass")
	seedTariffs()
	seedSettings()
	seedClub()
	e := &env{t: t, h: buildHandler()}
	e.login("root", "rootpass")
	e.ok("POST", "/api/shifts/open", M{"opening_balance": 100})
	r := e.ok("POST", "/api/pcs", M{"name": "PC1"})
	e.pc, e.token = int64(r["id"].(float64)), r["agent_token"].(string)
	e.agentOK("GET", "/agent/status/"+itoa(e.pc), nil)
	return e
}

func (e *env) do(method, path string, body any, agent bool) (int, M) {
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	if agent {
		req.Header.Set("X-PC-Token", e.token)
	} else if e.cookie != nil {
		req.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieName && !agent {
			e.cookie = c
		}
	}
	out := M{}
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (e *env) ok(method, path string, body any) M {
	e.t.Helper()
	code, out := e.do(method, path, body, false)
	if code != 200 {
		e.t.Fatalf("%s %s → %d %v", method, path, code, out)
	}
	return out
}

func (e *env) agentOK(method, path string, body any) M {
	e.t.Helper()
	code, out := e.do(method, path, body, true)
	if code != 200 {
		e.t.Fatalf("агент %s %s → %d %v", method, path, code, out)
	}
	return out
}

func (e *env) fails(want int, method, path string, body any) {
	e.t.Helper()
	if code, out := e.do(method, path, body, false); code != want {
		e.t.Fatalf("%s %s → %d %v, ожидали %d", method, path, code, out, want)
	}
}

func (e *env) login(u, p string) {
	e.t.Helper()
	e.cookie = nil
	e.ok("POST", "/api/login", M{"username": u, "password": p})
}

func (e *env) eq(what string, got any, want float64) {
	e.t.Helper()
	// допуск: сервер считает по секундам, тест не мгновенный
	if g, ok := got.(float64); !ok || math.Abs(g-want) > 0.1 {
		e.t.Fatalf("%s = %v, ожидали %v", what, got, want)
	}
}

func (e *env) tariff(body M) int64 { return int64(e.ok("POST", "/api/tariffs", body)["id"].(float64)) }

func (e *env) start(body M) int64 {
	e.t.Helper()
	body["pc_id"] = e.pc
	return int64(e.ok("POST", "/api/sessions", body)["session"].(M)["id"].(float64))
}

// played делает вид, что сеанс идёт уже столько минут.
func played(id, minutes int64) {
	db.Exec("UPDATE sessions SET started_at = started_at - ?, ends_at = ends_at - ? WHERE id = ?", minutes*60, minutes*60, id)
}

func (e *env) totals() M { return e.ok("GET", "/api/shifts/current", nil)["totals"].(M) }

func (e *env) client(name string, balance float64) int64 {
	return int64(e.ok("POST", "/api/clients", M{"name": name, "password": "123", "balance": balance})["id"].(float64))
}

func (e *env) balance(id int64) float64 {
	b, _ := clientBalance(db, id)
	return b
}

func TestGuestPostpayReachesCashbox(t *testing.T) {
	e := newEnv(t)
	id := e.start(M{"tariff_id": e.tariff(M{"name": "Открытый", "kind": "open", "price_per_hour": 60})})
	played(id, 90)
	e.eq("к оплате", e.ok("POST", "/api/sessions/"+itoa(id)+"/stop", nil)["due"], 90)
	e.eq("касса до оплаты", e.totals()["total_sales"], 0)
	if n := len(e.ok("GET", "/api/sessions/unpaid", nil)["sessions"].([]any)); n != 1 {
		t.Fatalf("неоплаченных %d", n)
	}
	e.ok("POST", "/api/sessions/"+itoa(id)+"/pay", M{"method": "card"})
	e.fails(400, "POST", "/api/sessions/"+itoa(id)+"/pay", M{"method": "card"})
	e.eq("карта", e.totals()["total_card"], 90)
}

func TestBalanceSpendingIsNotRevenueTwice(t *testing.T) {
	e := newEnv(t)
	c := e.client("Иван", 100)
	p := int64(e.ok("POST", "/api/products", M{"name": "Кола", "price": 30, "stock": 5})["id"].(float64))
	e.start(M{"client_id": c, "minutes": 60, "method": "balance"})
	e.agentOK("POST", "/api/agent/buy", M{"pc_id": e.pc, "product_id": p})
	if b := e.balance(c); b != 10 {
		t.Fatalf("баланс %v", b)
	}
	tot := e.totals()
	e.eq("выручка", tot["total_sales"], 100)
	e.eq("наличные", tot["total_cash"], 100)
	e.eq("с баланса", tot["total_balance"], 90)
}

func TestExtendPackageAddsOnlyRequestedTime(t *testing.T) {
	e := newEnv(t)
	id := e.start(M{"tariff_id": e.tariff(M{"name": "5ч", "kind": "package", "duration_minutes": 300, "package_price": 200})})
	q := e.ok("POST", "/api/sessions/quote", M{"session_id": id, "minutes": 60})
	r := e.ok("POST", "/api/sessions/"+itoa(id)+"/add-time", M{"minutes": 60})
	e.eq("секунды", r["seconds"], 3600)
	e.eq("сумма", r["amount"], 60)
	e.eq("расчёт заранее", q["amount"], 60)
}

func TestOpenSessionCannotBePrepaid(t *testing.T) {
	e := newEnv(t)
	id := e.start(M{"tariff_id": e.tariff(M{"name": "О", "kind": "open", "price_per_hour": 60})})
	e.fails(400, "POST", "/api/sessions/"+itoa(id)+"/add-time", M{"minutes": 60})
	e.eq("касса", e.totals()["total_sales"], 0)
}

func TestRefunds(t *testing.T) {
	e := newEnv(t)
	id := e.start(M{"minutes": 60}) // гость, 60 наличными
	played(id, 15)
	r := e.ok("POST", "/api/sessions/"+itoa(id)+"/stop", nil)
	e.eq("возврат", r["refund"], 45)
	if r["refund_to"] != "cash" {
		t.Fatal(r["refund_to"])
	}
	e.eq("наличные", e.totals()["total_cash"], 15)

	c := e.client("Пётр", 0)
	id = e.start(M{"minutes": 60, "client_id": c})
	played(id, 30)
	e.agentOK("POST", "/api/agent/client-logout", M{"pc_id": e.pc})
	if b := e.balance(c); math.Abs(b-30) > 0.1 {
		t.Fatalf("клиенту вернулось %v", b)
	}
	e.eq("наличные", e.totals()["total_cash"], 75)
}

func TestExtensionGoesToCurrentShift(t *testing.T) {
	e := newEnv(t)
	id := e.start(M{"minutes": 60})
	r := e.ok("POST", "/api/shifts/close", M{"closing_balance": 150})
	e.eq("ожидалось в кассе", r["expected_cash"], 160)
	e.eq("расхождение", r["difference"], -10)
	e.fails(400, "POST", "/api/sessions/"+itoa(id)+"/add-time", M{"minutes": 30}) // смена закрыта
	e.ok("POST", "/api/shifts/open", M{"opening_balance": 0})
	e.ok("POST", "/api/sessions/"+itoa(id)+"/add-time", M{"minutes": 30})
	e.eq("новая смена", e.totals()["total_cash"], 30)
}

func TestReportPeriodAndLimit(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 1200; i++ {
		record(db, txRecord{Kind: TxTopup, Amount: 1, Method: "cash"})
	}
	db.Exec("UPDATE transactions SET created_at = created_at - 86400 WHERE id <= 200")
	e.eq("всего", e.ok("GET", "/api/reports/transactions?limit=5", nil)["total_sales"], 1200)
	today := e.ok("GET", "/api/reports/transactions?from="+itoa(nowUnix()-3600), nil)
	if v := today["total_sales"].(float64); v >= 1200 || v < 1000 {
		t.Fatalf("за период %v", v)
	}
}

func TestParallelStartsAndStops(t *testing.T) {
	e := newEnv(t)
	c := e.client("Олег", 100)
	race := func(path string, body M) (okCount int) {
		var wg sync.WaitGroup
		var mu sync.Mutex
		cookie := e.cookie
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				x := env{t: t, h: e.h, cookie: cookie}
				if code, _ := x.do("POST", path, body, false); code == 200 {
					mu.Lock()
					okCount++
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
		return
	}
	if n := race("/api/sessions", M{"pc_id": e.pc, "client_id": c, "minutes": 60, "method": "balance"}); n != 1 {
		t.Fatalf("запущено %d сеансов", n)
	}
	s, _ := activeSessionOnPC(db, e.pc)
	if n := race("/api/sessions/"+itoa(s.ID)+"/stop", nil); n != 1 {
		t.Fatalf("остановлено %d раз", n)
	}
	if b := e.balance(c); b > 100 || b < 99.9 {
		t.Fatalf("баланс %v", b)
	}
}

func TestFailedPaymentLeavesNoSession(t *testing.T) {
	e := newEnv(t)
	c := e.client("Бедный", 0)
	e.fails(400, "POST", "/api/sessions", M{"pc_id": e.pc, "client_id": c, "minutes": 60, "method": "balance"})
	if s, _ := activeSessionOnPC(db, e.pc); s != nil {
		t.Fatal("сеанс остался без оплаты")
	}
}

func TestGuestCannotDodgeOpenBillByRegistering(t *testing.T) {
	e := newEnv(t)
	id := e.start(M{"tariff_id": e.tariff(M{"name": "О", "kind": "open", "price_per_hour": 60})})
	e.agentOK("POST", "/api/agent/client-register", M{"pc_id": e.pc, "name": "Хитрец", "password": "1"})
	played(id, 60)
	if code, _ := e.do("POST", "/api/agent/client-logout", M{"pc_id": e.pc}, true); code != 400 {
		t.Fatal("гость завершил сеанс сам")
	}
	e.eq("к оплате", e.ok("POST", "/api/sessions/"+itoa(id)+"/stop", nil)["due"], 60)
}

func TestSelfSession(t *testing.T) {
	e := newEnv(t)
	c := e.client("Иван", 60)
	r := e.agentOK("POST", "/api/agent/client-login", M{"pc_id": e.pc, "login": "иван", "password": "123"}) // регистр кириллицы
	if r["session_started"] != true {
		t.Fatal(r)
	}
	s, _ := activeSessionOnPC(db, e.pc)
	e.eq("время по балансу", float64(s.TotalSeconds), 3600)
	played(s.ID, 30)
	p := int64(e.ok("POST", "/api/products", M{"name": "Пицца", "price": 40, "stock": 5})["id"].(float64))
	if code, _ := e.do("POST", "/api/agent/buy", M{"pc_id": e.pc, "product_id": p}, true); code != 400 {
		t.Fatal("потрачены уже наигранные деньги")
	}
	e.ok("POST", "/api/clients/"+itoa(c)+"/deposit", M{"amount": 60})
	s, _ = activeSessionOnPC(db, e.pc)
	e.eq("время после пополнения", float64(s.TotalSeconds), 7200)
	e.agentOK("POST", "/api/agent/client-logout", M{"pc_id": e.pc})
	if b := e.balance(c); b < 89.9 || b > 90 {
		t.Fatalf("баланс %v", b)
	}
}

func TestExpiredSessionEnds(t *testing.T) {
	e := newEnv(t)
	id := e.start(M{"minutes": 60})
	played(id, 61)
	tickSessions()
	s, _ := loadSession(db, id)
	if s.Status != SessionEnded || s.FinalAmount != 60 {
		t.Fatalf("%+v", s)
	}
	if e.agentOK("GET", "/agent/status/"+itoa(e.pc), nil)["locked"] != true {
		t.Fatal("ПК не заблокирован")
	}
}

func TestPauseLocksAndFreezesTime(t *testing.T) {
	e := newEnv(t)
	id := e.start(M{"minutes": 60})
	e.ok("POST", "/api/sessions/"+itoa(id)+"/pause", nil)
	st := e.agentOK("GET", "/agent/status/"+itoa(e.pc), nil)
	if st["locked"] != true || st["paused"] != true {
		t.Fatal(st)
	}
	db.Exec("UPDATE sessions SET started_at = started_at - 1800, ends_at = ends_at - 1800, paused_at = paused_at - 1800 WHERE id = ?", id)
	e.ok("POST", "/api/sessions/"+itoa(id)+"/resume", nil)
	s, _ := loadSession(db, id)
	if s.RemainingSeconds < 3598 || activeSeconds(s, nowUnix()) > 2 {
		t.Fatalf("остаток %d, сыграно %d", s.RemainingSeconds, activeSeconds(s, nowUnix()))
	}
}

func TestBonusToBalance(t *testing.T) {
	e := newEnv(t)
	c := e.client("Б", 200) // 5% → 10 бонусов
	e.ok("POST", "/api/clients/"+itoa(c)+"/use-bonus", M{"points": 10})
	e.fails(400, "POST", "/api/clients/"+itoa(c)+"/use-bonus", M{"points": 1})
	if b := e.balance(c); b != 210 {
		t.Fatalf("баланс %v", b)
	}
	e.eq("выручка", e.totals()["total_sales"], 200)
}

func TestAccessControl(t *testing.T) {
	e := newEnv(t)
	e.ok("PUT", "/api/settings", M{"telegram_bot_token": "secret"})
	uid := int64(e.ok("POST", "/api/users", M{"username": "kassir", "password": "p", "role": "cashier"})["id"].(float64))
	root := e.cookie
	e.login("kassir", "p")
	cashier := e.cookie
	if e.ok("GET", "/api/settings", nil)["telegram_bot_token"] != "" {
		t.Fatal("кассир видит токен бота")
	}
	e.cookie = root
	e.ok("PUT", "/api/users/"+itoa(uid), M{"active": false})
	e.cookie = cashier
	e.fails(401, "GET", "/api/pcs", nil)

	// выход из киоска: пароль root подходит, без токена ПК — отказ, подбор блокируется
	e.agentOK("POST", "/api/agent/exit-auth", M{"password": "rootpass"})
	e.fails(401, "POST", "/api/agent/exit-auth", M{"password": "rootpass"})
	code := 0
	for i := 0; i <= maxFails; i++ {
		code, _ = e.do("POST", "/api/agent/exit-auth", M{"password": "x"}, true)
	}
	if code != 429 {
		t.Fatalf("подбор не заблокирован: %d", code)
	}
}

func TestCommandsExpireAndRunOnce(t *testing.T) {
	e := newEnv(t)
	status := func() int {
		return len(e.agentOK("GET", "/agent/status/"+itoa(e.pc), nil)["commands"].([]any))
	}
	e.ok("POST", "/api/pcs/"+itoa(e.pc)+"/command", M{"kind": "reboot"})
	if a, b := status(), status(); a != 1 || b != 0 {
		t.Fatalf("команда отдана %d и %d раз", a, b)
	}
	e.ok("POST", "/api/pcs/"+itoa(e.pc)+"/command", M{"kind": "shutdown"})
	db.Exec("UPDATE pc_commands SET created_at = created_at - 600")
	if status() != 0 {
		t.Fatal("старая команда сработала")
	}
}

func TestBookingsDoNotOverlap(t *testing.T) {
	e := newEnv(t)
	now := nowUnix()
	b := M{"pc_id": e.pc, "client": "A", "start_at": now + 1800, "end_at": now + 7200}
	e.ok("POST", "/api/bookings", b)
	e.fails(409, "POST", "/api/bookings", b)
	r := e.ok("POST", "/api/sessions", M{"pc_id": e.pc, "minutes": 60})
	if !strings.Contains(r["warning"].(string), "бронь") {
		t.Fatal("нет предупреждения о брони")
	}
}

func TestBackupAndCSV(t *testing.T) {
	e := newEnv(t)
	e.start(M{"minutes": 60, "note": "=1+1"})
	req := httptest.NewRequest("GET", "/api/reports/export.csv", nil)
	req.AddCookie(e.cookie)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), "60.00") || strings.Contains(w.Body.String(), ";=1+1") {
		t.Fatal(w.Body.String())
	}
	if db.driver == "postgres" {
		return
	}
	if err := backupDB(); err != nil {
		t.Fatal(err)
	}
	if f, _ := filepath.Glob(filepath.Join(dataDir(), "backups", "*.db")); len(f) != 1 {
		t.Fatal("копия не создана")
	}
}
