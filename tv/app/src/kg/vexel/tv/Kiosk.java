package kg.vexel.tv;

import android.app.Activity;
import android.app.admin.DevicePolicyManager;
import android.content.ComponentName;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.pm.ResolveInfo;

import java.util.List;

/**
 * Полная блокировка пульта — если приложение владелец устройства: режим киоска Android (lock task),
 * «Домой» и «Недавние» не работают, после включения ТВ сразу Vexel TV.
 * Без владельца — сторож возвращает приложение на экран, а кнопки пульта глушит само приложение.
 */
final class Kiosk {
    private Kiosk() { }

    static ComponentName admin(Context c) { return new ComponentName(c, AdminReceiver.class); }

    static boolean owner(Context c) {
        DevicePolicyManager dpm = c.getSystemService(DevicePolicyManager.class);
        return dpm != null && dpm.isDeviceOwnerApp(c.getPackageName());
    }

    /** Включить: главный экран ТВ — Vexel TV, киоск Android. */
    static void enter(Activity a) {
        KeeperService.start(a);
        if (!owner(a)) return;
        DevicePolicyManager dpm = a.getSystemService(DevicePolicyManager.class);
        try {
            dpm.setLockTaskPackages(admin(a), new String[]{a.getPackageName()});
            IntentFilter home = new IntentFilter(Intent.ACTION_MAIN);
            home.addCategory(Intent.CATEGORY_HOME);
            home.addCategory(Intent.CATEGORY_DEFAULT);
            dpm.addPersistentPreferredActivity(admin(a), home, new ComponentName(a, MainActivity.class));
            // кнопка питания и её меню работают и в киоске
            if (android.os.Build.VERSION.SDK_INT >= 28)
                dpm.setLockTaskFeatures(admin(a), DevicePolicyManager.LOCK_TASK_FEATURE_GLOBAL_ACTIONS);
            a.startLockTask();
        } catch (Exception ignored) { }
    }

    /** Выйти на время (режим администратора). */
    static void leave(Activity a) {
        try { a.stopLockTask(); } catch (Exception ignored) { }
    }

    /** Снять защиту совсем: перестать быть владельцем устройства (после этого приложение можно удалить). */
    static void release(Context a) {
        if (a instanceof Activity) leave((Activity) a);
        if (!owner(a)) return;
        DevicePolicyManager dpm = a.getSystemService(DevicePolicyManager.class);
        try {
            dpm.clearPackagePersistentPreferredActivities(admin(a), a.getPackageName());
            dpm.setLockTaskPackages(admin(a), new String[0]);
            dpm.clearDeviceOwnerApp(a.getPackageName());
        } catch (Exception ignored) { }
    }

    /** Открыть родной главный экран ТВ (в режиме администратора). */
    static void openTvHome(Context c) {
        Intent home = new Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_HOME);
        List<ResolveInfo> list = c.getPackageManager().queryIntentActivities(home, 0);
        for (ResolveInfo r : list) {
            if (r.activityInfo.packageName.equals(c.getPackageName())) continue;
            c.startActivity(new Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_HOME)
                    .setClassName(r.activityInfo.packageName, r.activityInfo.name).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
            return;
        }
        Intent leanback = c.getPackageManager().getLeanbackLaunchIntentForPackage("com.google.android.tvlauncher");
        if (leanback != null) c.startActivity(leanback.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
    }
}
