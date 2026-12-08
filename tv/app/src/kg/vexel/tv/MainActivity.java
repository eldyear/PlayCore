package kg.vexel.tv;

import android.app.Activity;
import android.content.Intent;
import android.graphics.Color;
import android.graphics.Typeface;
import android.media.tv.TvContract;
import android.media.tv.TvInputInfo;
import android.media.tv.TvInputManager;
import android.media.tv.TvView;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.provider.Settings;
import android.text.InputType;
import android.view.Gravity;
import android.view.KeyEvent;
import android.view.View;
import android.view.WindowManager;
import android.view.inputmethod.EditorInfo;
import android.widget.Button;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import org.json.JSONArray;
import org.json.JSONObject;

import java.security.SecureRandom;
import java.text.SimpleDateFormat;
import java.util.ArrayList;
import java.util.Date;
import java.util.List;
import java.util.Locale;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/**
 * Vexel TV: приставка на HDMI показывается внутри приложения (TvView), сверху — наши экраны.
 * Время кончилось — картинка и звук приставки убираются, экран «Время вышло».
 * Пульт заблокирован; выход для администратора: 5 раз «Назад», удержание «Назад» или 7 раз «ОК» → пароль.
 */
public class MainActivity extends Activity {
    static final int PLAY = Color.rgb(64, 200, 190);
    static final int WARN = Color.rgb(255, 112, 48);
    static final int FLOOR = Color.rgb(15, 42, 41);
    static final int PLATE = Color.rgb(242, 244, 238);
    static final int INK = Color.rgb(234, 236, 230);

    private final Handler ui = new Handler(Looper.getMainLooper());
    private final ExecutorService io = Executors.newSingleThreadExecutor();
    private Config cfg;

    private FrameLayout root;
    private TvView tv;
    private String tunedInput = "";
    private FrameLayout lock, plateBox;
    private PixelFill lockFill, plateFill;
    private TextView lockHint, plate, msg;
    private String lockName = "";
    private ScrollView panelScroll;
    private LinearLayout panel;
    private boolean panelOpen;

    // состояние с сервера
    private JSONObject status;
    private long statusAt;      // когда пришёл (мс, часы ТВ)
    private long offsetMs;      // часы сервера − часы ТВ
    private long playedUntil;   // когда в последний раз шла игра — чтобы показать «Время вышло», а не «Свободен»
    private long lastShell;
    private boolean polling;

    // выход: 5 раз «Назад»
    private int backCount, okCount;
    private long okFirst;
    private long backFirst;
    private int wrong;
    private long blockedUntil;

    // привязка
    private String pairCode = "";

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        cfg = new Config(this);
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        root = new FrameLayout(this);
        root.setBackgroundColor(Color.BLACK);
        tv = new TvView(this);
        root.addView(tv, match());
        buildLock();
        plateBox = new FrameLayout(this) {
            @Override
            protected void onMeasure(int ws, int hs) {
                super.onMeasure(ws, hs); // размер — по тексту; заливка растягивается на него
                plateFill.measure(View.MeasureSpec.makeMeasureSpec(getMeasuredWidth(), View.MeasureSpec.EXACTLY),
                        View.MeasureSpec.makeMeasureSpec(getMeasuredHeight(), View.MeasureSpec.EXACTLY));
            }
        };
        plateBox.setBackgroundColor(PLATE);
        plateFill = new PixelFill(this);
        plateFill.setCell(dp(4), .6f);
        plateFill.setGridAlpha(.55f);
        plateFill.setEvery(60);
        plateBox.addView(plateFill, match());
        plate = text("", 26, true, FLOOR);
        plate.setPadding(dp(22), dp(12), dp(22), dp(12));
        plateBox.addView(plate, new FrameLayout.LayoutParams(-2, -2));
        plateBox.setVisibility(View.GONE);
        FrameLayout.LayoutParams pp = new FrameLayout.LayoutParams(-2, -2, Gravity.TOP | Gravity.END);
        pp.topMargin = pp.rightMargin = dp(32);
        root.addView(plateBox, pp);
        msg = text("", 22, false, FLOOR);
        msg.setBackgroundColor(PLATE);
        msg.setPadding(dp(24), dp(14), dp(24), dp(14));
        msg.setVisibility(View.GONE);
        FrameLayout.LayoutParams mp = new FrameLayout.LayoutParams(-2, -2, Gravity.BOTTOM | Gravity.CENTER_HORIZONTAL);
        mp.bottomMargin = dp(48);
        root.addView(msg, mp);
        panelScroll = new ScrollView(this);
        panelScroll.setBackgroundColor(FLOOR);
        panel = new LinearLayout(this);
        panel.setOrientation(LinearLayout.VERTICAL);
        panel.setPadding(dp(96), dp(48), dp(96), dp(48));
        panelScroll.addView(panel);
        panelScroll.setVisibility(View.GONE);
        root.addView(panelScroll, match());
        setContentView(root);
        KeeperService.start(this);
    }

    @Override
    protected void onStart() {
        super.onStart();
        KeeperService.back(this);
    }

    @Override
    protected void onStop() {
        if (!isChangingConfigurations()) KeeperService.left(this);
        super.onStop();
    }

    // «Домой» нажали — закрыть экран заставкой сразу, не дожидаясь onStop
    @Override
    protected void onUserLeaveHint() {
        super.onUserLeaveHint();
        if (!cfg.adminMode()) KeeperService.left(this);
    }

    @Override
    protected void onResume() {
        super.onResume();
        hideSystemUi();
        if (!cfg.paired()) { showServerSetup(); return; }
        if (cfg.input().isEmpty()) { showInputPicker(); return; }
        if (cfg.adminMode()) showAdminMenu();
        else { closePanel(); Kiosk.enter(this); }
        startLoop();
    }

    @Override
    protected void onDestroy() {
        ui.removeCallbacksAndMessages(null);
        io.shutdownNow();
        super.onDestroy();
    }

    // ================= Работа =================

    private void startLoop() {
        if (polling) return;
        polling = true;
        ui.post(new Runnable() {
            @Override public void run() {
                poll();
                ui.postDelayed(this, 3000);
            }
        });
        ui.post(new Runnable() {
            @Override public void run() {
                render();
                ui.postDelayed(this, 1000);
            }
        });
    }

    private void poll() {
        if (!cfg.paired()) return;
        final String base = cfg.server(), token = cfg.token();
        final long id = cfg.pcId();
        io.execute(() -> {
            try {
                JSONObject s = Api.get(base, "/agent/status/" + id, token);
                long now = System.currentTimeMillis();
                ui.post(() -> apply(s, now));
                if (now - lastShell > 60000) {
                    lastShell = now;
                    boolean ok = Kiosk.owner(this) || Settings.canDrawOverlays(this);
                    Api.post(base, "/api/agent/shell", token, new JSONObject().put("pc_id", id).put("shell_ok", ok));
                }
                JSONArray cmds = s.optJSONArray("commands");
                for (int i = 0; cmds != null && i < cmds.length(); i++)
                    Api.post(base, "/api/agent/command-ack", token, new JSONObject().put("id", cmds.getJSONObject(i).optLong("id")).put("status", "done"));
                JSONArray msgs = s.optJSONArray("messages");
                for (int i = 0; msgs != null && i < msgs.length(); i++)
                    Api.post(base, "/api/agent/message-ack", token, new JSONObject().put("id", msgs.getJSONObject(i).optLong("id")));
            } catch (Api.Fail f) {
                if (f.code == 401) ui.post(() -> showMessage("ТВ отвязан от сервера. Администратор: 5 раз «Назад» → привязать заново."));
            } catch (Exception ignored) { }
        });
    }

    private void apply(JSONObject s, long now) {
        status = s;
        statusAt = now;
        offsetMs = s.optLong("server_time") * 1000 - now;
        String eh = s.optString("exit_hash", "");
        if (!eh.isEmpty()) cfg.setExitHash(eh); // пароль выхода сменили в панели
        JSONArray msgs = s.optJSONArray("messages");
        if (msgs != null && msgs.length() > 0) showMessage(msgs.optJSONObject(msgs.length() - 1).optString("message"));
        render();
    }

    /** Можно ли сейчас играть: по последнему ответу сервера и часам (связь могла пропасть). */
    private boolean canPlay(long now) {
        if (status == null || status.optBoolean("paused")) return false;
        if (online(now) && status.optBoolean("locked")) return false; // сервер на связи — его слово главное
        boolean open = status.optBoolean("session_open");
        long ends = status.optLong("ends_at") * 1000 - offsetMs;
        if (open) return !status.optBoolean("locked") && now - statusAt < 3 * 60000; // открытый тариф без связи — до 3 минут
        return ends > now && status.optLong("ends_at") > 0;
    }

    private boolean online(long now) { return status != null && now - statusAt < 20000; }

    private void render() {
        if (!cfg.paired() || cfg.input().isEmpty()) return;
        long now = System.currentTimeMillis();
        if (cfg.adminMode()) { untune(); return; }
        boolean play = canPlay(now);
        if (play) {
            playedUntil = now;
            tune();
            lock.setVisibility(View.GONE);
            long left = (status.optLong("ends_at") * 1000 - offsetMs - now) / 1000;
            if (!status.optBoolean("session_open") && left <= 300) {
                plate.setText("Осталось " + left / 60 + ":" + String.format(Locale.ROOT, "%02d", left % 60));
                plateFill.set(Math.max(0, left) / 300f, left <= 60 ? WARN : PLAY, true);
                plateBox.setVisibility(View.VISIBLE);
            } else plateBox.setVisibility(View.GONE);
            return;
        }
        untune();
        plateBox.setVisibility(View.GONE);
        lock.setVisibility(View.VISIBLE);
        String name = status != null ? status.optString("pc_name", cfg.pcName()) : cfg.pcName();
        lockName = name.isEmpty() ? "VEXEL" : name;
        JSONObject booking = status != null ? status.optJSONObject("booking") : null;
        if (!online(now) && status == null) {
            setLock(WARN, "Нет связи", "Нет связи с сервером. Позовите администратора — приставка включится сама, когда связь вернётся.");
        } else if (status != null && status.optBoolean("paused")) {
            setLock(PLAY, "Пауза", "Время не идёт. Продолжить можно у администратора.");
        } else if (booking != null) {
            String at = new SimpleDateFormat("HH:mm", Locale.ROOT).format(new Date(booking.optLong("start_at") * 1000));
            String who = booking.optString("client");
            setLock(WARN, "Бронь на " + at, "Приставка ждёт гостя по брони" + (who.isEmpty() ? "" : " (" + who + ")") + ". Спросите администратора о свободных местах.");
        } else if (now - playedUntil < 120000) {
            setLock(WARN, "Время вышло", "Продлить можно у администратора — игра продолжится с того же места.");
        } else if (!online(now)) {
            setLock(WARN, "Нет связи", "Нет связи с сервером. Позовите администратора.");
        } else {
            setLock(PLAY, "Свободно", "Оплатите время у администратора — приставка включится сама.");
        }
    }

    private void setLock(int color, String title, String hint) {
        lockFill.set(.6f, color, true);
        // название места и состояние — пиксельным шрифтом по клеткам сетки; описание — обычным на тёмной стороне
        lockFill.setText(new String[]{lockName, title}, new int[]{4, 2}, INK, dp(52), dp(40),
                (int) (getResources().getDisplayMetrics().widthPixels * 0.56f));
        lock.setContentDescription(lockName + ". " + title + ". " + hint);
        lockHint.setText(hint);
    }

    private void tune() {
        String in = cfg.input();
        if (in.equals(tunedInput)) return;
        if (in.equals("none")) { tunedInput = in; return; } // проверка без HDMI: просто чёрный экран
        try {
            tv.setVisibility(View.VISIBLE);
            tv.tune(in, TvContract.buildChannelUriForPassthroughInput(in));
            tunedInput = in;
        } catch (Exception e) {
            showMessage("Не удалось открыть вход HDMI: " + e.getClass().getSimpleName());
        }
    }

    private void untune() {
        if (tunedInput.isEmpty()) return;
        try { tv.reset(); } catch (Exception ignored) { }
        tv.setVisibility(View.INVISIBLE);
        tunedInput = "";
    }

    private void showMessage(String s) {
        if (s == null || s.isEmpty()) return;
        msg.setText(s);
        msg.setVisibility(View.VISIBLE);
        ui.removeCallbacks(hideMsg);
        ui.postDelayed(hideMsg, 12000);
    }

    private final Runnable hideMsg = () -> msg.setVisibility(View.GONE);

    // ================= Пульт =================

    @Override
    public boolean dispatchKeyEvent(KeyEvent e) {
        int k = e.getKeyCode();
        if (passThrough(k)) return super.dispatchKeyEvent(e);
        boolean running = cfg.paired() && !cfg.input().isEmpty();
        if (panelOpen) {
            // в меню и формах пульт работает как обычно; «Назад» закрывает окно пароля / меню
            if (k == KeyEvent.KEYCODE_BACK && running && !cfg.adminMode()) {
                if (e.getAction() == KeyEvent.ACTION_UP) closePanel();
                return true;
            }
            if (k == KeyEvent.KEYCODE_BACK && !running) return true;
            return super.dispatchKeyEvent(e);
        }
        if (isBack(k) && e.getAction() == KeyEvent.ACTION_DOWN) {
            if (e.getRepeatCount() == 0) {
                long now = System.currentTimeMillis();
                if (now - backFirst > 6000) { backFirst = now; backCount = 0; }
                if (++backCount >= 5) { backCount = 0; showExitDialog(); }
            } else if (e.getRepeatCount() == 40) { // «Назад» удерживают ~3 секунды
                backCount = 0;
                showExitDialog();
            }
        }
        if ((k == KeyEvent.KEYCODE_DPAD_CENTER || k == KeyEvent.KEYCODE_ENTER) && e.getAction() == KeyEvent.ACTION_DOWN && e.getRepeatCount() == 0) {
            long now = System.currentTimeMillis();
            if (now - okFirst > 6000) { okFirst = now; okCount = 0; }
            if (++okCount >= 7) { okCount = 0; showExitDialog(); } // запасной вход, если «Назад» пульт не присылает
        }
        return true; // остальные кнопки пульта глушим
    }

    /** Кнопки, которые никогда не глушим: питание и громкость. */
    private static boolean passThrough(int k) {
        switch (k) {
            case KeyEvent.KEYCODE_POWER: case KeyEvent.KEYCODE_TV_POWER: case KeyEvent.KEYCODE_SLEEP:
            case KeyEvent.KEYCODE_SOFT_SLEEP: case KeyEvent.KEYCODE_WAKEUP:
            case KeyEvent.KEYCODE_VOLUME_UP: case KeyEvent.KEYCODE_VOLUME_DOWN: case KeyEvent.KEYCODE_VOLUME_MUTE:
                return true;
            default:
                return false;
        }
    }

    /** «Назад» на разных пультах приходит по-разному. */
    private static boolean isBack(int k) {
        return k == KeyEvent.KEYCODE_BACK || k == KeyEvent.KEYCODE_ESCAPE || k == KeyEvent.KEYCODE_DEL;
    }

    @Override
    public void onBackPressed() { /* обрабатывается в dispatchKeyEvent */ }

    // ================= Выход для администратора =================

    private void showExitDialog() {
        openPanel();
        title("Вход администратора");
        if (System.currentTimeMillis() < blockedUntil) {
            note("Слишком много неверных паролей. Подождите минуту.");
            button("Закрыть", v -> closePanel());
            return;
        }
        note("Аварийный пароль (задан при привязке) или пароль администратора панели.");
        EditText pass = field("", true);
        TextView err = note("");
        err.setTextColor(WARN);
        Button ok = button("Войти", v -> {});
        ok.setOnClickListener(v -> {
            String p = pass.getText().toString();
            if (p.isEmpty()) return;
            ok.setEnabled(false);
            err.setText("Проверяем…");
            final String base = cfg.server(), token = cfg.token();
            io.execute(() -> {
                boolean good = cfg.checkLocal(p);
                if (!good) {
                    try {
                        Api.post(base, "/api/agent/exit-auth", token, new JSONObject().put("password", p));
                        good = true;
                        cfg.rememberAdmin(p);
                    } catch (Exception ignored) { }
                }
                final boolean fine = good;
                ui.post(() -> {
                    ok.setEnabled(true);
                    if (fine) { wrong = 0; showAdminMenu(); return; }
                    if (++wrong >= 5) { wrong = 0; blockedUntil = System.currentTimeMillis() + 60000; closePanel(); return; }
                    err.setText("Неверный пароль");
                    pass.setText("");
                });
            });
        });
        pass.setOnEditorActionListener((v, a, ev) -> { if (a == EditorInfo.IME_ACTION_DONE) ok.performClick(); return true; });
        button("Отмена", v -> closePanel());
        pass.requestFocus();
    }

    private void showAdminMenu() {
        openPanel();
        title("Администратор");
        long left = (cfg.adminUntil() - System.currentTimeMillis()) / 60000;
        note("Место: " + cfg.pcName() + "\n"
                + "Защита пульта: " + (Kiosk.owner(this) ? "полная (владелец устройства)" : "сторож (приложение возвращается само)") + "\n"
                + (cfg.adminMode() ? "Киоск выключен ещё " + Math.max(1, left + 1) + " мин" : "Киоск работает"));
        if (cfg.adminMode()) button("Включить киоск сейчас", v -> { cfg.setAdminUntil(0); closePanel(); Kiosk.enter(this); render(); });
        else button("Вернуться к работе", v -> closePanel());
        button("Выйти из Vexel на 15 минут", v -> leaveFor(15, null));
        button("Настройки телевизора (15 минут)", v -> leaveFor(15, new Intent(Settings.ACTION_SETTINGS)));
        button("Выбрать вход HDMI", v -> showInputPicker());
        button("Привязать заново (сменить сервер или место)", v -> {
            cfg.unpair();
            untune();
            showServerSetup();
        });
        button("Снять защиту совсем (перед удалением)", v -> {
            Kiosk.release(this);
            cfg.setAdminUntil(System.currentTimeMillis() + 24L * 3600 * 1000);
            stopService(new Intent(this, KeeperService.class));
            showAdminMenu();
            note("Защита снята на сутки. Удалить: Настройки → Приложения → Vexel TV → Удалить.");
        });
    }

    private void leaveFor(int minutes, Intent then) {
        cfg.setAdminUntil(System.currentTimeMillis() + minutes * 60000L);
        Kiosk.leave(this);
        untune();
        closePanel();
        try {
            if (then != null) startActivity(then.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
            else Kiosk.openTvHome(this);
        } catch (Exception e) {
            showMessage("Не открылось: " + e.getClass().getSimpleName());
        }
    }

    // ================= Настройка и привязка =================

    private void showServerSetup() {
        Kiosk.leave(this);
        openPanel();
        title("Vexel TV — настройка");
        note("Адрес сервера Vexel в сети клуба, например 192.168.1.10:8080");
        EditText addr = field(cfg.server().isEmpty() ? "http://" : cfg.server(), false);
        addr.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        TextView err = note("");
        err.setTextColor(WARN);
        Button next = button("Далее", v -> {});
        next.setOnClickListener(v -> {
            String url = Api.trim(addr.getText().toString());
            err.setText("Проверяем связь…");
            io.execute(() -> {
                try {
                    Api.get(url, "/api/health", null);
                    ui.post(() -> { cfg.setServer(url); showPairing(); });
                } catch (Exception e) {
                    ui.post(() -> err.setText("Сервер не отвечает по адресу " + url + ". Проверьте адрес и сеть."));
                }
            });
        });
        if (!Settings.canDrawOverlays(this) && !Kiosk.owner(this)) {
            note("\nЧтобы приложение возвращалось на экран само, разрешите ему показ поверх других приложений:");
            button("Разрешить показ поверх других приложений", v -> {
                try {
                    startActivity(new Intent(Settings.ACTION_MANAGE_OVERLAY_PERMISSION, Uri.parse("package:" + getPackageName())));
                } catch (Exception e) {
                    note("На этом ТВ нет такого экрана. С компьютера: adb shell appops set kg.vexel.tv SYSTEM_ALERT_WINDOW allow");
                }
            });
        }
        note("\nПолная блокировка пульта (рекомендуется), один раз с компьютера:\n"
                + "adb shell dpm set-device-owner kg.vexel.tv/.AdminReceiver\n"
                + "Если ТВ ответит, что есть аккаунты, — удалите аккаунт Google в настройках ТВ и повторите.");
        addr.requestFocus();
    }

    private void showPairing() {
        openPanel();
        pairCode = String.format(Locale.ROOT, "%06d", new SecureRandom().nextInt(1000000));
        title("Привяжите ТВ в панели");
        note("В панели Vexel: Зал → Компьютеры → место-консоль (тип «Консоль») → «Привязать ТВ», и введите код:");
        TextView code = text(pairCode.substring(0, 3) + " " + pairCode.substring(3), 96, true, PLAY);
        panel.addView(code);
        TextView st = note("Ждём подтверждения…");
        button("Изменить адрес сервера", v -> showServerSetup());
        final String code6 = pairCode, base = cfg.server(), device = Build.MANUFACTURER + " " + Build.MODEL;
        io.execute(() -> {
            try {
                Api.post(base, "/api/agent/pair/start", null, new JSONObject().put("code", code6).put("device", device));
            } catch (Exception e) {
                ui.post(() -> st.setText("Не получилось: " + e.getMessage()));
                return;
            }
            while (code6.equals(pairCode) && !cfg.paired()) {
                try {
                    Thread.sleep(2000);
                    JSONObject r = Api.get(base, "/api/agent/pair/" + code6, null);
                    if (r.has("token")) {
                        cfg.savePair(r.getLong("pc_id"), r.optString("pc_name"), r.getString("token"), r.optString("exit_hash"));
                        ui.post(this::showInputPicker);
                        return;
                    }
                } catch (Api.Fail f) {
                    if (f.code == 404) { ui.post(this::showPairing); return; } // код устарел — новый
                } catch (InterruptedException ie) {
                    return;
                } catch (Exception ignored) { }
            }
        });
    }

    private void showInputPicker() {
        openPanel();
        title("Куда подключена приставка?");
        List<TvInputInfo> list = hdmiInputs();
        if (list.isEmpty()) {
            note("Телевизор не показал ни одного входа HDMI. Проверьте, что это Android TV, и подключите приставку.");
            button("Проверить ещё раз", v -> showInputPicker());
            button("Продолжить без HDMI (проверка экранов)", v -> {
                cfg.setInput("none");
                cfg.setAdminUntil(0);
                closePanel();
                Kiosk.enter(this);
                startLoop();
                render();
            });
            return;
        }
        note("Выберите вход HDMI с приставкой " + (cfg.pcName().isEmpty() ? "" : "для «" + cfg.pcName() + "»") + ":");
        for (TvInputInfo in : list) {
            final String id = in.getId();
            CharSequence l = in.loadLabel(this);
            button((l == null || l.length() == 0 ? id : l.toString()) + (id.equals(cfg.input()) ? "  ✓" : ""), v -> {
                cfg.setInput(id);
                cfg.setAdminUntil(0);
                closePanel();
                Kiosk.enter(this);
                startLoop();
                render();
            });
        }
    }

    private List<TvInputInfo> hdmiInputs() {
        List<TvInputInfo> out = new ArrayList<>();
        try {
            TvInputManager m = getSystemService(TvInputManager.class);
            for (TvInputInfo in : m.getTvInputList())
                if (in.getType() == TvInputInfo.TYPE_HDMI || in.isPassthroughInput()) out.add(in);
        } catch (Exception ignored) { }
        return out;
    }

    // ================= Вёрстка =================

    private void buildLock() {
        lock = new FrameLayout(this);
        lock.setBackgroundColor(FLOOR);
        lockFill = new PixelFill(this);
        lockFill.setCell(dp(4), .3f);
        lockFill.setGridAlpha(.4f);
        lockFill.setEvery(60);
        lock.addView(lockFill, match());
        // логотип и подсказка — на тёмной стороне, справа внизу
        LinearLayout corner = new LinearLayout(this);
        corner.setOrientation(LinearLayout.VERTICAL);
        corner.setGravity(Gravity.END);
        android.widget.ImageView logo = new android.widget.ImageView(this);
        logo.setImageResource(R.drawable.logo);
        logo.setAdjustViewBounds(true);
        logo.setScaleType(android.widget.ImageView.ScaleType.FIT_END);
        logo.setContentDescription("Vexel");
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(dp(260), -2);
        lp.bottomMargin = dp(20);
        corner.addView(logo, lp);
        lockHint = text("", 24, false, INK);
        lockHint.setMaxWidth(dp(420));
        lockHint.setGravity(Gravity.END);
        corner.addView(lockHint, new LinearLayout.LayoutParams(-2, -2));
        FrameLayout.LayoutParams hp = new FrameLayout.LayoutParams(-2, -2, Gravity.BOTTOM | Gravity.END);
        hp.rightMargin = hp.bottomMargin = dp(56);
        lock.addView(corner, hp);
        root.addView(lock, match());
    }

    private void openPanel() {
        panel.removeAllViews();
        panelScroll.setVisibility(View.VISIBLE);
        panelOpen = true;
    }

    private void closePanel() {
        panelScroll.setVisibility(View.GONE);
        panelOpen = false;
        hideSystemUi();
    }

    private void title(String s) { panel.addView(text(s, 36, true, INK)); }

    private TextView note(String s) {
        TextView t = text(s, 18, false, INK);
        t.setPadding(0, dp(8), 0, dp(8));
        panel.addView(t);
        return t;
    }

    private EditText field(String value, boolean password) {
        EditText e = new EditText(this);
        e.setText(value);
        e.setSingleLine(true);
        e.setTextSize(22);
        e.setTextColor(FLOOR);
        e.setBackgroundColor(PLATE);
        e.setPadding(dp(16), dp(12), dp(16), dp(12));
        e.setImeOptions(EditorInfo.IME_ACTION_DONE);
        if (password) e.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        LinearLayout.LayoutParams p = new LinearLayout.LayoutParams(dp(640), -2);
        p.topMargin = dp(8);
        panel.addView(e, p);
        return e;
    }

    private Button button(String s, View.OnClickListener l) {
        Button b = new Button(this);
        b.setText(s);
        b.setAllCaps(false);
        b.setTextSize(20);
        b.setOnClickListener(l);
        LinearLayout.LayoutParams p = new LinearLayout.LayoutParams(dp(640), -2);
        p.topMargin = dp(8);
        panel.addView(b, p);
        if (panel.getChildCount() > 0 && !(panel.findFocus() instanceof EditText)) b.post(() -> { if (panel.findFocus() == null) b.requestFocus(); });
        return b;
    }

    private TextView text(String s, int sp, boolean bold, int color) {
        TextView t = new TextView(this);
        t.setText(s);
        t.setTextSize(sp);
        t.setTextColor(color);
        if (bold) t.setTypeface(Typeface.DEFAULT_BOLD);
        return t;
    }

    private void hideSystemUi() {
        getWindow().getDecorView().setSystemUiVisibility(View.SYSTEM_UI_FLAG_FULLSCREEN | View.SYSTEM_UI_FLAG_HIDE_NAVIGATION
                | View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY | View.SYSTEM_UI_FLAG_LAYOUT_STABLE);
    }

    private static FrameLayout.LayoutParams match() { return new FrameLayout.LayoutParams(-1, -1); }

    private float sp(float v) { return v * getResources().getDisplayMetrics().scaledDensity; }

    private int dp(int v) { return (int) (v * getResources().getDisplayMetrics().density); }
}
