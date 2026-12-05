package kg.vexel.tv;

import android.app.admin.DeviceAdminReceiver;

/** Нужен, чтобы стать владельцем устройства (adb shell dpm set-device-owner kg.vexel.tv/.AdminReceiver). */
public class AdminReceiver extends DeviceAdminReceiver { }
