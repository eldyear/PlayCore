package kg.vexel.tv;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;

/**
 * Сторож: если Vexel TV ушёл с экрана (кнопка источника, «Домой», чужое приложение) и не включён
 * режим администратора — через секунду возвращает его. Нужен, когда ТВ не дал стать владельцем устройства.
 */
public class KeeperService extends Service {
    static volatile boolean visible;
    private final Handler h = new Handler(Looper.getMainLooper());

    static void start(Context c) {
        try { c.startForegroundService(new Intent(c, KeeperService.class)); } catch (Exception ignored) { }
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        NotificationManager nm = getSystemService(NotificationManager.class);
        nm.createNotificationChannel(new NotificationChannel("keeper", "Vexel TV", NotificationManager.IMPORTANCE_MIN));
        startForeground(1, new Notification.Builder(this, "keeper").setSmallIcon(android.R.drawable.ic_lock_lock)
                .setContentTitle("Vexel TV следит за временем").build());
        h.removeCallbacksAndMessages(null);
        h.post(this::tick);
        return START_STICKY;
    }

    private void tick() {
        Config cfg = new Config(this);
        if (!visible && cfg.paired() && !cfg.adminMode()) {
            try {
                startActivity(new Intent(this, MainActivity.class)
                        .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_REORDER_TO_FRONT));
            } catch (Exception ignored) { }
        }
        h.postDelayed(this::tick, 1200);
    }

    @Override
    public void onDestroy() {
        h.removeCallbacksAndMessages(null);
        super.onDestroy();
    }

    @Override
    public IBinder onBind(Intent i) { return null; }
}
