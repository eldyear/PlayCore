package kg.vexel.tv;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;

/**
 * Аварийное снятие защиты с компьютера, если пульт не помогает:
 *   adb shell am broadcast -a kg.vexel.tv.RESCUE -n kg.vexel.tv/.RescueReceiver
 * Принимается только от adb (нужно системное разрешение DUMP, у обычных приложений его нет).
 */
public class RescueReceiver extends BroadcastReceiver {
    @Override
    public void onReceive(Context c, Intent i) {
        Kiosk.release(c);
        new Config(c).setAdminUntil(System.currentTimeMillis() + 24L * 3600 * 1000);
        c.stopService(new Intent(c, KeeperService.class));
        setResultData("Vexel TV: защита снята на сутки, владелец устройства снят");
    }
}
