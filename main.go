package main

import (
	"embed"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/joho/godotenv"
)

//go:embed templates/index.html
var indexHTML []byte

//go:embed web/app.css web/*.woff2
var webFiles embed.FS

//go:embed Vexel-1.svg
var logo []byte

//go:embed Vexel-2.svg
var wordmark []byte

//go:embed Vexel-4.svg
var favicon []byte

func main() {
	initLogFile()
	stop := make(chan os.Signal, 1)
	if len(os.Args) > 1 && !supervised() {
		windowsCommand(os.Args[1:], stop) // установщик и служба Windows
	}
	loadEnv()
	if !supervised() && os.Getenv("VEXEL_SUPERVISE") != "0" {
		openPanelIfService() // двойной щелчок по программе, когда сервер уже работает службой
		os.Exit(supervise(stop))
	}
	log.Printf("Vexel %s", version)
	initDB()

	// Начальный администратор и демо-данные
	seedAdmin(os.Getenv("ADMIN_USER"), os.Getenv("ADMIN_PASS"))
	seedTariffs()
	seedSettings()
	seedClub()
	fixOpenRates()

	go every(time.Second, "сеансы", tickSessions)
	go every(10*time.Second, "уведомления", tickNotifications)
	go every(15*time.Second, "связь с ПК", tickPCOffline)
	go every(time.Hour, "обслуживание", tickMaintenance)
	go every(30*time.Second, "брони", tickBookings)

	port := getPort()
	cert, key := os.Getenv("TLS_CERT"), os.Getenv("TLS_KEY")
	controller := &ServerController{}
	if err := controller.Start("0.0.0.0:"+port, buildHandler(), cert, key); err != nil {
		log.Printf("Ошибка запуска сервера: %v", err)
		if runtime.GOOS != "windows" || asService() {
			os.Exit(1) // Docker/systemd/служба перезапустит; на Windows ошибку видно в трее
		}
	}

	scheme := "http"
	if cert != "" && key != "" {
		scheme = "https"
	}
	runTray(controller, scheme+"://localhost:"+port)
}

// every выполняет задачу по кругу; сбой одной итерации не роняет сервер.
func every(d time.Duration, name string, fn func()) {
	for {
		func() {
			defer func() {
				if e := recover(); e != nil {
					log.Printf("сбой задачи «%s»: %v", name, e)
				}
			}()
			fn()
		}()
		time.Sleep(d)
	}
}

func buildHandler() http.Handler { return limitBody(buildMux()) }

func loadEnv() {
	// .env рядом с exe (Windows) и в рабочем каталоге (Docker)
	if dir, err := exeDir(); err == nil {
		_ = godotenv.Load(filepath.Join(dir, ".env"))
	}
	_ = godotenv.Load()
}

// resolvePath превращает относительный путь в путь относительно каталога exe
// (чтобы БД всегда лежала рядом с exe, а не в случайном рабочем каталоге).
func resolvePath(path string) string {
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	dir, err := exeDir()
	if err != nil {
		return path
	}
	return filepath.Join(dir, path)
}

func getPort() string {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	return port
}

func buildMux() *http.ServeMux {
	mux := http.NewServeMux()

	// --- Публичное ---
	mux.HandleFunc("POST /api/login", loginHandler)
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(runHeader, os.Getenv(envRun)) // сторож отличает свой процесс от чужого на том же порту
		writeJSON(w, 200, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /agent/status/{id}", agentStatusHandler)

	// --- Авторизованное ---
	mux.HandleFunc("GET /api/me", authMiddleware(meHandler))
	mux.HandleFunc("POST /api/logout", authMiddleware(logoutHandler))

	// ПК
	mux.HandleFunc("GET /api/pcs", authMiddleware(pcsListHandler))
	mux.HandleFunc("POST /api/pcs", adminMiddleware(pcCreateHandler))
	mux.HandleFunc("PUT /api/pcs/{id}", adminMiddleware(pcUpdateHandler))
	mux.HandleFunc("DELETE /api/pcs/{id}", adminMiddleware(pcDeleteHandler))
	mux.HandleFunc("POST /api/pcs/{id}/rotate-token", adminMiddleware(pcRotateTokenHandler))
	mux.HandleFunc("POST /api/pcs/{id}/command", authMiddleware(pcCommandHandler))
	mux.HandleFunc("POST /api/pcs/command-all", authMiddleware(pcCommandAllHandler))
	mux.HandleFunc("POST /api/pcs/{id}/message", authMiddleware(pcMessageHandler))
	mux.HandleFunc("POST /api/pcs/message-all", authMiddleware(pcMessageAllHandler))
	mux.HandleFunc("PUT /api/pcs/{id}/layout", adminMiddleware(pcLayoutHandler))
	mux.HandleFunc("POST /api/pcs/{id}/maintenance", adminMiddleware(pcMaintenanceHandler))
	mux.HandleFunc("POST /api/pcs/{id}/windows-tune", adminMiddleware(pcWindowsTuneHandler))
	mux.HandleFunc("POST /api/pcs/{id}/wake", authMiddleware(pcWakeHandler))
	mux.HandleFunc("POST /api/agent/command-ack", agentCommandAckHandler)
	mux.HandleFunc("POST /api/agent/message-ack", agentMessageAckHandler)
	mux.HandleFunc("POST /api/agent/hardware", agentHardwareHandler)
	mux.HandleFunc("POST /api/agent/shell", agentShellHandler)
	mux.HandleFunc("POST /api/agent/client-login", agentClientLoginHandler)
	mux.HandleFunc("GET /agent/offers/{id}", agentOffersHandler)
	mux.HandleFunc("POST /api/agent/buy-time", agentBuyTimeHandler)
	mux.HandleFunc("POST /api/agent/promo", agentPromoHandler)
	mux.HandleFunc("POST /api/agent/client-register", agentClientRegisterHandler)
	mux.HandleFunc("POST /api/agent/client-logout", agentClientLogoutHandler)
	mux.HandleFunc("POST /api/agent/call", agentCallHandler)
	mux.HandleFunc("POST /api/agent/buy", agentBuyHandler)
	mux.HandleFunc("GET /agent/products/{id}", agentProductsHandler)

	// Вызовы администратора (админка)
	mux.HandleFunc("GET /api/calls", authMiddleware(callsListHandler))
	mux.HandleFunc("POST /api/calls/{id}/resolve", authMiddleware(callResolveHandler))

	// Отзывы клиентов
	mux.HandleFunc("GET /api/reviews", authMiddleware(reviewsListHandler))
	mux.HandleFunc("POST /api/reviews", authMiddleware(reviewCreateHandler))
	mux.HandleFunc("DELETE /api/reviews/{id}", adminMiddleware(reviewDeleteHandler))

	// Объявления (контент на экранах ПК)
	mux.HandleFunc("GET /api/announcements", authMiddleware(announcementsListHandler))
	mux.HandleFunc("POST /api/announcements", adminMiddleware(announcementCreateHandler))
	mux.HandleFunc("PUT /api/announcements/{id}", adminMiddleware(announcementUpdateHandler))
	mux.HandleFunc("DELETE /api/announcements/{id}", adminMiddleware(announcementDeleteHandler))

	// Бронирование
	mux.HandleFunc("GET /api/bookings", authMiddleware(bookingsListHandler))
	mux.HandleFunc("POST /api/bookings", authMiddleware(bookingCreateHandler))
	mux.HandleFunc("PUT /api/bookings/{id}", authMiddleware(bookingUpdateHandler))
	mux.HandleFunc("DELETE /api/bookings/{id}", authMiddleware(bookingDeleteHandler))
	mux.HandleFunc("POST /api/bookings/{id}/arrive", authMiddleware(bookingActionHandler("arrive")))
	mux.HandleFunc("POST /api/bookings/{id}/cancel", authMiddleware(bookingActionHandler("cancel")))

	// Сессии
	mux.HandleFunc("POST /api/sessions", authMiddleware(sessionStartHandler))
	mux.HandleFunc("POST /api/sessions/bulk", authMiddleware(sessionBulkStartHandler))
	mux.HandleFunc("POST /api/sessions/{id}/add-time", authMiddleware(sessionAddTimeHandler))
	mux.HandleFunc("POST /api/sessions/{id}/penalty", authMiddleware(sessionPenaltyHandler))
	mux.HandleFunc("POST /api/sessions/{id}/pause", authMiddleware(sessionPauseHandler))
	mux.HandleFunc("POST /api/sessions/{id}/resume", authMiddleware(sessionResumeHandler))
	mux.HandleFunc("POST /api/sessions/{id}/stop", authMiddleware(sessionStopHandler))
	mux.HandleFunc("POST /api/sessions/{id}/pay", authMiddleware(sessionPayHandler))
	mux.HandleFunc("POST /api/sessions/{id}/move", authMiddleware(sessionMoveHandler))
	mux.HandleFunc("POST /api/sessions/quote", authMiddleware(sessionQuoteHandler))
	mux.HandleFunc("GET /api/sessions/unpaid", authMiddleware(sessionsUnpaidHandler))
	mux.HandleFunc("GET /api/sessions/active", authMiddleware(sessionsActiveHandler))
	mux.HandleFunc("GET /api/sessions/history", authMiddleware(sessionsHistoryHandler))

	// Тарифы
	mux.HandleFunc("GET /api/tariffs", authMiddleware(tariffsListHandler))
	mux.HandleFunc("GET /api/zones", authMiddleware(zonesListHandler))
	mux.HandleFunc("POST /api/zones", adminMiddleware(zoneCreateHandler))
	mux.HandleFunc("PUT /api/zones/{id}", adminMiddleware(zoneUpdateHandler))
	mux.HandleFunc("DELETE /api/zones/{id}", adminMiddleware(zoneDeleteHandler))
	mux.HandleFunc("POST /api/tariffs", adminMiddleware(tariffCreateHandler))
	mux.HandleFunc("PUT /api/tariffs/{id}", adminMiddleware(tariffUpdateHandler))
	mux.HandleFunc("DELETE /api/tariffs/{id}", adminMiddleware(tariffDeleteHandler))

	// Клиенты
	mux.HandleFunc("GET /api/clients", authMiddleware(clientsListHandler))
	mux.HandleFunc("POST /api/clients", adminMiddleware(clientCreateHandler))
	mux.HandleFunc("PUT /api/clients/{id}", adminMiddleware(clientUpdateHandler))
	mux.HandleFunc("DELETE /api/clients/{id}", adminMiddleware(clientDeleteHandler))
	mux.HandleFunc("POST /api/clients/{id}/deposit", authMiddleware(clientDepositHandler))
	mux.HandleFunc("POST /api/clients/{id}/use-bonus", authMiddleware(clientUseBonusHandler))
	mux.HandleFunc("POST /api/clients/{id}/promo", authMiddleware(clientPromoHandler))
	mux.HandleFunc("GET /api/loyalty", authMiddleware(loyaltyHandler))
	mux.HandleFunc("POST /api/levels", adminMiddleware(levelSaveHandler))
	mux.HandleFunc("PUT /api/levels/{id}", adminMiddleware(levelSaveHandler))
	mux.HandleFunc("DELETE /api/levels/{id}", adminMiddleware(levelDeleteHandler))
	mux.HandleFunc("POST /api/promos", adminMiddleware(promoSaveHandler))
	mux.HandleFunc("PUT /api/promos/{id}", adminMiddleware(promoSaveHandler))
	mux.HandleFunc("DELETE /api/promos/{id}", adminMiddleware(promoDeleteHandler))

	// Смены
	mux.HandleFunc("POST /api/shifts/open", authMiddleware(shiftOpenHandler))
	mux.HandleFunc("POST /api/shifts/close", authMiddleware(shiftCloseHandler))
	mux.HandleFunc("GET /api/shifts/current", authMiddleware(shiftCurrentHandler))
	mux.HandleFunc("GET /api/shifts/history", authMiddleware(shiftsHistoryHandler))

	// Отчёты
	mux.HandleFunc("GET /api/reports/transactions", authMiddleware(reportTransactionsHandler))

	mux.HandleFunc("GET /api/reports/export.csv", adminMiddleware(reportCSVHandler))

	// Настройки
	mux.HandleFunc("PUT /api/map", adminMiddleware(mapSettingsHandler))
	mux.HandleFunc("GET /api/settings", authMiddleware(settingsGetHandler))
	mux.HandleFunc("PUT /api/settings", ownerMiddleware(settingsPutHandler))

	// Фоновое изображение
	mux.HandleFunc("POST /api/background", ownerMiddleware(backgroundUploadHandler))
	mux.HandleFunc("GET /api/background", backgroundGetHandler)

	// Кастомные обложки (для не-Steam ярлыков)
	mux.HandleFunc("POST /api/covers", ownerMiddleware(coversUploadHandler))
	mux.HandleFunc("GET /api/covers", authMiddleware(coversListHandler))
	mux.HandleFunc("DELETE /api/covers/{name}", ownerMiddleware(coversDeleteHandler))
	mux.HandleFunc("GET /api/covers/{name}", coversGetHandler)

	// Товары / склад
	mux.HandleFunc("GET /api/products", authMiddleware(productsListHandler))
	mux.HandleFunc("POST /api/products", adminMiddleware(productCreateHandler))
	mux.HandleFunc("PUT /api/products/{id}", adminMiddleware(productUpdateHandler))
	mux.HandleFunc("DELETE /api/products/{id}", adminMiddleware(productDeleteHandler))
	mux.HandleFunc("POST /api/products/{id}/sell", authMiddleware(productSellHandler))
	mux.HandleFunc("POST /api/products/{id}/restock", adminMiddleware(productRestockHandler))
	mux.HandleFunc("GET /api/sales", authMiddleware(salesListHandler))

	// Telegram-тест
	mux.HandleFunc("POST /api/telegram/test", ownerMiddleware(telegramTestHandler))

	// Журнал действий (владелец + root)
	mux.HandleFunc("GET /api/audit", ownerMiddleware(auditLogListHandler))

	// Клубы и подписки (root)
	mux.HandleFunc("GET /api/clubs", rootMiddleware(clubsListHandler))
	mux.HandleFunc("POST /api/clubs", rootMiddleware(clubCreateHandler))
	mux.HandleFunc("POST /api/subscriptions", rootMiddleware(subscriptionUpdateHandler))

	// Выход в Windows с агента (проверка пароля админа)
	mux.HandleFunc("POST /api/agent/exit-auth", agentExitAuthHandler)
	mux.HandleFunc("POST /api/agent/pair/start", agentPairStartHandler)
	mux.HandleFunc("GET /api/agent/pair/{code}", agentPairPollHandler)
	mux.HandleFunc("GET /api/pair/waiting", adminMiddleware(pairListHandler))
	mux.HandleFunc("POST /api/pcs/{id}/pair", adminMiddleware(pcPairHandler))

	// Общий образ (бездисковые ПК): ПК узнаётся по MAC
	mux.HandleFunc("POST /api/agent/identify", agentIdentifyHandler)
	mux.HandleFunc("GET /api/mac/waiting", adminMiddleware(macWaitingHandler))
	mux.HandleFunc("POST /api/mac/image-key", adminMiddleware(imageKeyHandler))
	mux.HandleFunc("POST /api/pcs/{id}/mac-bind", adminMiddleware(pcMacBindHandler))
	mux.HandleFunc("DELETE /api/pcs/{id}/mac-bind", adminMiddleware(pcMacUnbindHandler))
	mux.HandleFunc("POST /api/pcs/{id}/exit-password", adminMiddleware(pcExitPasswordHandler))

	// Обновления лаунчера и сервера
	mux.HandleFunc("GET /api/updates", ownerMiddleware(updatesGetHandler))
	mux.HandleFunc("POST /api/updates", ownerMiddleware(updateUploadHandler))
	mux.HandleFunc("POST /api/updates/launcher", ownerMiddleware(launcherRolloutHandler))
	mux.HandleFunc("POST /api/updates/server", ownerMiddleware(serverApplyHandler))
	mux.HandleFunc("POST /api/updates/server/rollback", ownerMiddleware(serverRollbackHandler))
	mux.HandleFunc("GET /agent/update/{id}", agentUpdateHandler)
	mux.HandleFunc("GET /agent/update/{id}/file", agentUpdateFileHandler)
	mux.HandleFunc("POST /agent/update/{id}/result", agentUpdateResultHandler)

	// Пользователи (только админ)
	mux.HandleFunc("GET /api/users", adminMiddleware(usersListHandler))
	mux.HandleFunc("POST /api/users", adminMiddleware(userCreateHandler))
	mux.HandleFunc("PUT /api/users/{id}", adminMiddleware(userUpdateHandler))
	mux.HandleFunc("DELETE /api/users/{id}", adminMiddleware(userDeleteHandler))

	// --- Фронтенд ---
	for _, name := range []string{"app.css", "commissioner.woff2", "tektur.woff2"} {
		mux.HandleFunc("GET /"+name, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "max-age=3600")
			http.ServeFileFS(w, r, webFiles, "web/"+name)
		})
	}
	mux.HandleFunc("GET /logo.svg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "max-age=86400")
		w.Write(logo)
	})
	mux.HandleFunc("GET /wordmark.svg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "max-age=86400")
		w.Write(wordmark)
	})
	mux.HandleFunc("GET /favicon.svg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "max-age=86400")
		w.Write(favicon)
	})
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(indexHTML)
	})

	return mux
}
