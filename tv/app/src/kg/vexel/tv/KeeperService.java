package kg.vexel.tv;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.graphics.PixelFormat;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.provider.Settings;
import android.view.Gravity;
import android.view.KeyEvent;
import android.view.View;
import android.view.WindowManager;
import android.widget.FrameLayout;

/**
 * Сторож — нужен, когда ТВ не дал стать владельцем устройства. Работает по событию, а не опросом:
 * пока Vexel TV на экране, сторож ничего не проверяет.
 *
 * Ушли с экрана («Домой», кнопка источника, чужое приложение) без режима администратора:
 * 1) сразу закрываем экран заставкой Vexel — окно «поверх других приложений»; оно глотает кнопки пульта.
 *    Окно нужно потому, что после «Домой» Android ~5 секунд не даёт приложениям открывать свои экраны
 *    (защита переключения приложений), а на окна поверх эта защита не действует;
 * 2) пытаемся вернуть приложение, пока не получится (обычно через эти 5 секунд); вернулось — заставку убираем.
 */
public class KeeperService extends Service {
    static volatile boolean visible;
    private static final String LEFT = "left", BACK = "back";
    private final Handler h = new Handler(Looper.getMainLooper());
    private View cover;

    static void start(Context c) { send(c, null); }

    /** Приложение ушло с экрана. */
    static void left(Context c) { visible = false; send(c, LEFT); }

    /** Приложение снова на экране. */
    static void back(Context c) { visible = true; send(c, BACK); }

    private static void send(Context c, String action) {
        try { c.startForegroundService(new Intent(c, KeeperService.class).setAction(action)); } catch (Exception ignored) { }
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        NotificationManager nm = getSystemService(NotificationManager.class);
        nm.createNotificationChannel(new NotificationChannel("keeper", "Vexel TV", NotificationManager.IMPORTANCE_MIN));
        startForeground(1, new Notification.Builder(this, "keeper").setSmallIcon(android.R.drawable.ic_lock_lock)
                .setContentTitle("Vexel TV следит за временем").build());
        String a = intent == null ? null : intent.getAction();
        h.removeCallbacksAndMessages(null);
        if (BACK.equals(a)) hideCover();
        else {
            if (LEFT.equals(a) && keep()) showCover();
            h.post(this::tick);
        }
        return START_STICKY;
    }

    private boolean keep() {
        Config cfg = new Config(this);
        return cfg.paired() && !cfg.adminMode();
    }

    private void tick() {
        if (visible) { hideCover(); return; } // на экране — дальше не следим до следующего ухода
        Config cfg = new Config(this);
        if (!cfg.paired()) { hideCover(); return; }
        if (cfg.adminMode()) {
            // администратор вышел на время — вернёмся, когда оно кончится
            hideCover();
            h.postDelayed(this::tick, Math.max(1000, cfg.adminUntil() - System.currentTimeMillis() + 500));
            return;
        }
        android.os.PowerManager pm = getSystemService(android.os.PowerManager.class);
        if (pm != null && !pm.isInteractive()) { h.postDelayed(this::tick, 3000); return; } // экран выключен — ждём
        if (cover == null) showCover(); // например, после включения ТВ
        try {
            startActivity(new Intent(this, MainActivity.class)
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_REORDER_TO_FRONT));
        } catch (Exception ignored) { }
        h.postDelayed(this::tick, 700); // только пока приложение не вернулось
    }

    private void showCover() {
        if (cover != null || !Settings.canDrawOverlays(this)) return;
        FrameLayout v = new FrameLayout(this) {
            @Override
            public boolean dispatchKeyEvent(KeyEvent e) {
                int k = e.getKeyCode();
                // громкость и питание — системе, остальные кнопки пульта никуда не идут
                return k != KeyEvent.KEYCODE_VOLUME_UP && k != KeyEvent.KEYCODE_VOLUME_DOWN
                        && k != KeyEvent.KEYCODE_VOLUME_MUTE && k != KeyEvent.KEYCODE_POWER || super.dispatchKeyEvent(e);
            }
        };
        v.setBackgroundColor(MainActivity.FLOOR);
        PixelFill fill = new PixelFill(this);
        float d = getResources().getDisplayMetrics().density;
        fill.setCell(Math.round(4 * d), .3f);
        fill.setGridAlpha(.4f);
        fill.set(.6f, MainActivity.PLAY, false);
        String name = new Config(this).pcName();
        fill.setText(new String[]{name.isEmpty() ? "VEXEL" : name}, new int[]{4}, MainActivity.INK,
                Math.round(52 * d), Math.round(40 * d), (int) (getResources().getDisplayMetrics().widthPixels * .56f));
        v.addView(fill, new FrameLayout.LayoutParams(-1, -1));
        v.setFocusable(true);
        v.setFocusableInTouchMode(true);
        WindowManager.LayoutParams lp = new WindowManager.LayoutParams(-1, -1,
                WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY,
                WindowManager.LayoutParams.FLAG_FULLSCREEN | WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN,
                PixelFormat.OPAQUE);
        lp.gravity = Gravity.TOP | Gravity.START;
        try {
            getSystemService(WindowManager.class).addView(v, lp);
            v.requestFocus();
            cover = v;
        } catch (Exception ignored) { }
    }

    private void hideCover() {
        if (cover == null) return;
        try { getSystemService(WindowManager.class).removeView(cover); } catch (Exception ignored) { }
        cover = null;
    }

    @Override
    public void onDestroy() {
        h.removeCallbacksAndMessages(null);
        hideCover();
        super.onDestroy();
    }

    @Override
    public IBinder onBind(Intent i) { return null; }
}
