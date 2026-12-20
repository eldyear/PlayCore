package main

import (
	"net"
	"net/http"
	"sync"
	"time"
)

// limiter ограничивает подбор паролей: после maxFails неудач подряд — пауза.
type limiter struct {
	mu    sync.Mutex
	fails map[string]*failEntry
}

type failEntry struct {
	n     int
	until time.Time
}

const (
	maxFails    = 8
	lockoutTime = 5 * time.Minute
)

var loginLimiter = &limiter{fails: map[string]*failEntry{}}

func (l *limiter) blocked(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.fails[key]
	return e != nil && e.n >= maxFails && time.Now().Before(e.until)
}

func (l *limiter) fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	e := l.fails[key]
	if e == nil || now.After(e.until) {
		e = &failEntry{}
		l.fails[key] = e
	}
	e.n++
	e.until = now.Add(lockoutTime)
	if len(l.fails) > 10000 {
		for k, v := range l.fails {
			if now.After(v.until) {
				delete(l.fails, k)
			}
		}
	}
}

func (l *limiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, key)
}

const tooManyTries = "Слишком много неудачных попыток. Подождите 5 минут"

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// limitBody не даёт завалить сервер огромным запросом (фон — до 10 МБ в base64).
func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit := int64(16 << 20)
		if r.Method == "POST" && r.URL.Path == "/api/updates" { // тело читается только после проверки прав владельца
			limit = maxUpdateSize
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}
