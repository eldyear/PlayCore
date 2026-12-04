package main

import (
	"log"
	"net"
	"net/http"
	"sync"
	"time"
)

// ServerController — управление HTTP-сервером (старт/стоп) для трея.
type ServerController struct {
	mu      sync.Mutex
	srv     *http.Server
	running bool
	cert    string
	key     string
}

// Start запускает сервер в фоне. Если уже запущен — ничего не делает.
func (c *ServerController) Start(addr string, handler http.Handler, cert, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running {
		return nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	c.running = true
	c.cert = cert
	c.key = key
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	c.srv = srv
	go func() {
		if cert != "" && key != "" {
			err = srv.ServeTLS(ln, cert, key)
		} else {
			err = srv.Serve(ln)
		}
		if err != http.ErrServerClosed {
			log.Printf("сервер остановлен: %v", err)
		}
		c.mu.Lock()
		if c.srv == srv { // не трогаем состояние, если сервер уже запустили заново
			c.running = false
		}
		c.mu.Unlock()
	}()
	return nil
}

// Stop останавливает сервер (закрывает слушатель).
func (c *ServerController) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running {
		c.srv.Close()
		c.running = false
	}
}

// IsRunning сообщает, запущен ли сервер.
func (c *ServerController) IsRunning() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running
}
