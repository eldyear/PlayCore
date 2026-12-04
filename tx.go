package main

import (
	"database/sql"
	"errors"
	"log"
	"net/http"
	"sync"
)

// Q — общий интерфейс для запросов: его реализуют и *DB, и *Tx.
// Внутри withTx нужно пользоваться только переданным Q: у SQLite одно
// соединение, и обращение к глобальному db внутри транзакции зависнет.
type Q interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
	Exec(query string, args ...any) (sql.Result, error)
	Insert(query string, args ...any) (int64, error)
}

// Tx — транзакция с перезаписью плейсхолдеров под драйвер.
type Tx struct {
	tx     *sql.Tx
	driver string
}

func (t *Tx) Query(query string, args ...any) (*sql.Rows, error) {
	return t.tx.Query(rebind(t.driver, query), args...)
}

func (t *Tx) QueryRow(query string, args ...any) *sql.Row {
	return t.tx.QueryRow(rebind(t.driver, query), args...)
}

func (t *Tx) Exec(query string, args ...any) (sql.Result, error) {
	return t.tx.Exec(rebind(t.driver, query), args...)
}

func (t *Tx) Insert(query string, args ...any) (int64, error) {
	return insertWith(t, t.driver, query, args...)
}

// Insert выполняет INSERT и возвращает автоинкрементный id.
func (d *DB) Insert(query string, args ...any) (int64, error) {
	return insertWith(d, d.driver, query, args...)
}

func insertWith(q Q, driver, query string, args ...any) (int64, error) {
	if driver == "postgres" {
		var id int64
		err := q.QueryRow(query+" RETURNING id", args...).Scan(&id)
		return id, err
	}
	res, err := q.Exec(query, args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// moneyMu сериализует денежные операции: проверка и списание идут одним шагом.
var moneyMu sync.Mutex

// withTx выполняет fn атомарно: либо применяется всё, либо ничего.
func withTx(fn func(q Q) error) error {
	moneyMu.Lock()
	defer moneyMu.Unlock()
	tx, err := db.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(&Tx{tx, db.driver}); err != nil {
		return err
	}
	return tx.Commit()
}

// run — Exec, от которого нужна только ошибка.
func run(q Q, query string, args ...any) error {
	_, err := q.Exec(query, args...)
	return err
}

// apiError — ошибка с HTTP-кодом, текст которой можно показать пользователю.
type apiError struct {
	code int
	msg  string
}

func (e apiError) Error() string { return e.msg }

func fail(code int, msg string) error { return apiError{code, msg} }

// writeAPIErr отдаёт понятную ошибку; внутренние подробности уходят в лог.
func writeAPIErr(w http.ResponseWriter, err error) {
	var ae apiError
	if errors.As(err, &ae) {
		writeErr(w, ae.code, ae.msg)
		return
	}
	log.Printf("ошибка операции: %v", err)
	writeErr(w, 500, "Внутренняя ошибка, операция отменена")
}
