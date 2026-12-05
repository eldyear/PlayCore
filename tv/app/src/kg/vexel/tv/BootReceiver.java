package kg.vexel.tv;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;

/** Включение ТВ или обновление приложения — сразу запускаем Vexel TV. */
public class BootReceiver extends BroadcastReceiver {
    @Override
    public void onReceive(Context c, Intent i) {
        KeeperService.start(c);
        try {
            c.startActivity(new Intent(c, MainActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        } catch (Exception ignored) { }
    }
}
