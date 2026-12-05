package kg.vexel.tvprobe;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.Service;
import android.content.Intent;
import android.graphics.PixelFormat;
import android.os.Build;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.view.Gravity;
import android.view.View;
import android.view.WindowManager;
import android.widget.TextView;

/**
 * Способ А: окна поверх всего, в том числе поверх входа HDMI.
 * Окна не берут фокус и касания — пульт продолжает работать; через 20 секунд всё убирается.
 */
public class OverlayService extends Service {
    private final Handler h = new Handler(Looper.getMainLooper());
    private WindowManager wm;
    private View plate, lock;
    private final TextView[] countdown = new TextView[1];

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        foreground();
        wm = (WindowManager) getSystemService(WINDOW_SERVICE);
        removeAll();
        h.removeCallbacksAndMessages(null);
        long delay = (intent != null ? intent.getIntExtra("delay", 10) : 10) * 1000L;
        h.postDelayed(this::showPlate, delay);
        h.postDelayed(() -> remove(plate), delay + 8000);
        h.postDelayed(this::showLock, delay + 10000);
        for (int s = 20; s >= 0; s--) {
            final int left = s;
            h.postDelayed(() -> { if (countdown[0] != null) countdown[0].setText("Исчезнет через " + left + " с"); }, delay + 10000 + (20 - s) * 1000L);
        }
        h.postDelayed(this::stopSelf, delay + 30000);
        return START_NOT_STICKY;
    }

    private void showPlate() {
        plate = Screens.plate(this);
        WindowManager.LayoutParams p = params(WindowManager.LayoutParams.WRAP_CONTENT, WindowManager.LayoutParams.WRAP_CONTENT);
        p.gravity = Gravity.TOP | Gravity.END;
        p.x = p.y = Screens.dp(this, 32);
        add(plate, p);
    }

    private void showLock() {
        lock = Screens.lock(this, countdown);
        add(lock, params(WindowManager.LayoutParams.MATCH_PARENT, WindowManager.LayoutParams.MATCH_PARENT));
    }

    private WindowManager.LayoutParams params(int w, int hgt) {
        int type = Build.VERSION.SDK_INT >= 26 ? WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY : WindowManager.LayoutParams.TYPE_PHONE;
        return new WindowManager.LayoutParams(w, hgt, type,
                WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE | WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE
                        | WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN | WindowManager.LayoutParams.FLAG_FULLSCREEN,
                PixelFormat.TRANSLUCENT);
    }

    private void add(View v, WindowManager.LayoutParams p) {
        try { wm.addView(v, p); } catch (Exception e) { android.util.Log.w("VexelProbe", "overlay", e); }
    }

    private void remove(View v) {
        if (v == null) return;
        try { wm.removeView(v); } catch (Exception ignored) { }
    }

    private void removeAll() {
        remove(plate);
        remove(lock);
        plate = lock = null;
    }

    private void foreground() {
        Notification.Builder b;
        if (Build.VERSION.SDK_INT >= 26) {
            NotificationManager nm = getSystemService(NotificationManager.class);
            nm.createNotificationChannel(new NotificationChannel("probe", "Проба Vexel", NotificationManager.IMPORTANCE_LOW));
            b = new Notification.Builder(this, "probe");
        } else {
            b = new Notification.Builder(this);
        }
        startForeground(1, b.setSmallIcon(android.R.drawable.ic_dialog_info).setContentTitle("Проба Vexel: тестовая заставка").build());
    }

    @Override
    public void onDestroy() {
        h.removeCallbacksAndMessages(null);
        removeAll();
        super.onDestroy();
    }

    @Override
    public IBinder onBind(Intent intent) { return null; }
}
