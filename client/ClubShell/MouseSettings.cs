using System;
using System.Diagnostics;
using System.IO;
using System.Runtime.InteropServices;
using System.Text.Json;

namespace Club.Shell;

/// <summary>
/// Настройки мыши Windows: гость может поменять скорость указателя, кнопки и колесо, а следующий гость
/// не должен получить их. Образец сохраняется в файл при запуске лаунчера (если файла нет) и после выхода
/// администратора из Windows; после ухода гостя настройки возвращаются к образцу.
/// </summary>
public static class MouseSettings
{
    [DllImport("user32.dll", SetLastError = true)] private static extern bool SystemParametersInfo(uint action, uint param, ref int value, uint ini);
    [DllImport("user32.dll", SetLastError = true)] private static extern bool SystemParametersInfo(uint action, uint param, int[] value, uint ini);
    [DllImport("user32.dll", SetLastError = true)] private static extern bool SystemParametersInfo(uint action, uint param, IntPtr value, uint ini);
    [DllImport("user32.dll")] private static extern int GetSystemMetrics(int index);
    [DllImport("user32.dll")] private static extern bool SwapMouseButton(bool swap);
    [DllImport("user32.dll")] private static extern uint GetDoubleClickTime();
    [DllImport("user32.dll")] private static extern bool SetDoubleClickTime(uint ms);

    private const uint SPI_GETMOUSE = 0x03, SPI_SETMOUSE = 0x04, SPI_GETWHEELSCROLLLINES = 0x68, SPI_SETWHEELSCROLLLINES = 0x69,
        SPI_GETMOUSESPEED = 0x70, SPI_SETMOUSESPEED = 0x71, Save = 0x01 | 0x02; // UPDATEINIFILE | SENDCHANGE

    public record State(int Speed, int[] Accel, bool Swapped, uint DoubleClick, int Wheel);

    private static string FilePath => Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "Vexel", "mouse.json");

    public static State Read()
    {
        int speed = 10, wheel = 3;
        var accel = new int[3];
        SystemParametersInfo(SPI_GETMOUSESPEED, 0, ref speed, 0);
        SystemParametersInfo(SPI_GETMOUSE, 0, accel, 0);
        SystemParametersInfo(SPI_GETWHEELSCROLLLINES, 0, ref wheel, 0);
        return new State(speed, accel, GetSystemMetrics(23) != 0, GetDoubleClickTime(), wheel); // 23 = SM_SWAPBUTTON
    }

    /// <summary>Запомнить текущие настройки как образец. force=false — только если образца ещё нет.</summary>
    public static void Remember(bool force)
    {
        try
        {
            if (!force && File.Exists(FilePath)) return;
            Directory.CreateDirectory(Path.GetDirectoryName(FilePath)!);
            File.WriteAllText(FilePath, JsonSerializer.Serialize(Read()));
        }
        catch (Exception ex) { Log.Write("мышь: образец не сохранён: " + ex.Message); }
    }

    /// <summary>Вернуть образец, если гость что-то поменял.</summary>
    public static void Restore()
    {
        try
        {
            if (!File.Exists(FilePath)) return;
            var want = JsonSerializer.Deserialize<State>(File.ReadAllText(FilePath));
            if (want?.Accel is not { Length: 3 }) return;
            var now = Read();
            var changed = false;
            if (now.Speed != want.Speed) { SetSpeed(want.Speed); changed = true; }
            if (!now.Accel.AsSpan().SequenceEqual(want.Accel)) { SystemParametersInfo(SPI_SETMOUSE, 0, want.Accel, Save); changed = true; }
            if (now.Swapped != want.Swapped) { SwapMouseButton(want.Swapped); changed = true; }
            if (now.DoubleClick != want.DoubleClick) { SetDoubleClickTime(want.DoubleClick); changed = true; }
            if (now.Wheel != want.Wheel) { SystemParametersInfo(SPI_SETWHEELSCROLLLINES, (uint)want.Wheel, IntPtr.Zero, Save); changed = true; }
            if (changed) Log.Write("мышь: настройки прошлого гостя сброшены");
        }
        catch (Exception ex) { Log.Write("мышь: не сброшено: " + ex.Message); }
    }

    // Изменения из окна «Мышь» лаунчера. Действуют сразу; после гостя Restore() вернёт образец.
    public const int MinSpeed = 1, MaxSpeed = 20, MinWheel = 1, MaxWheel = 20, MinDoubleClick = 200, MaxDoubleClick = 900;

    // Windows берёт скорость из pvParam, Wine — из uiParam; передаём в оба
    public static void SetSpeed(int v)
    {
        v = Math.Clamp(v, MinSpeed, MaxSpeed);
        SystemParametersInfo(SPI_SETMOUSESPEED, (uint)v, (IntPtr)v, Save);
    }

    public static void SetWheel(int v) => SystemParametersInfo(SPI_SETWHEELSCROLLLINES, (uint)Math.Clamp(v, MinWheel, MaxWheel), IntPtr.Zero, Save);

    public static void SetDoubleClick(int ms) => SetDoubleClickTime((uint)Math.Clamp(ms, MinDoubleClick, MaxDoubleClick));

    public static void SetSwapped(bool swap) => SwapMouseButton(swap);

    /// <summary>«Повышенная точность указателя» Windows (ускорение). Игроки обычно выключают.</summary>
    public static bool Precision(State s) => s.Accel is { Length: 3 } && s.Accel[2] != 0;

    public static void SetPrecision(bool on)
    {
        var a = Read().Accel;
        if (on) { a[0] = a[0] == 0 ? 6 : a[0]; a[1] = a[1] == 0 ? 10 : a[1]; a[2] = 1; }
        else a = new int[3];
        SystemParametersInfo(SPI_SETMOUSE, 0, a, Save);
    }

    /// <summary>Окно «Свойства: Мышь» (скорость, кнопки, колесо). Работает и без рабочего стола.</summary>
    public static bool OpenDialog()
    {
        try
        {
            Process.Start(new ProcessStartInfo("rundll32.exe", "shell32.dll,Control_RunDLL main.cpl") { UseShellExecute = false });
            return true;
        }
        catch (Exception ex)
        {
            Log.Write("мышь: окно настроек не открылось: " + ex.Message);
            return false;
        }
    }
}
