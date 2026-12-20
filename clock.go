package main

import (
	"log"
	"time"
)

// Время сеанса хранится по часам компьютера. Если их перевели назад (сама Windows после сверки времени или
// вручную), все сеансы стали бы длиннее на столько же. Поэтому каждую секунду сверяемся с монотонными
// часами, которые перевести нельзя, и сдвигаем идущие сеансы вслед за часами.
//
// Скачок вперёд только пишем в журнал: так же выглядит сон компьютера, а после сна время должно было пройти.

const clockTolerance = 2 * time.Second

var lastTick time.Time // только в tickSessions

func fixClockJump() {
	now, prev := time.Now(), lastTick
	lastTick = now
	if prev.IsZero() {
		return
	}
	applyClockJump(now.Round(0).Sub(prev.Round(0)) - now.Sub(prev)) // Round(0) убирает монотонные часы
}

func applyClockJump(jump time.Duration) {
	if jump >= -clockTolerance {
		if jump > time.Minute {
			log.Printf("часы сервера ушли вперёд на %v (перевод часов или сон)", jump.Round(time.Second))
		}
		return
	}
	d := int64(jump.Round(time.Second) / time.Second)
	err := withTx(func(q Q) error {
		return run(q, `UPDATE sessions SET started_at = started_at + ?, ends_at = ends_at + ?,
			paused_at = CASE WHEN paused_at > 0 THEN paused_at + ? ELSE 0 END WHERE status IN ('active','paused')`, d, d, d)
	})
	if err != nil {
		log.Printf("часы сервера перевели назад на %v, сеансы не сдвинуты: %v", -jump.Round(time.Second), err)
		return
	}
	log.Printf("часы сервера перевели назад на %v, идущие сеансы сдвинуты", -jump.Round(time.Second))
}
