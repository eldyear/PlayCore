using System;
using System.Linq;
using System.Runtime.InteropServices;
using Microsoft.Win32;

namespace Club.Shell;

/// <summary>
/// Запуск приложений из Microsoft Store (UWP/MSIX). Их exe лежат в закрытой папке WindowsApps,
/// запускать надо через активацию по AppUserModelID. Проводник для этого не нужен, что важно в киоске.
/// </summary>
public static class StoreApp
{
    private const string Packages = @"Software\Classes\Local Settings\Software\Microsoft\Windows\CurrentVersion\AppModel\Repository\Packages";

    /// <summary>Найти установленный пакет по имени и запустить его приложение.</summary>
    public static bool Launch(string packageName)
    {
        var aumid = FindAumid(packageName);
        if (aumid == null) return false;
        return Activate(aumid) || Explorer(aumid);
    }

    /// <summary>Имя пакета → «Семейство!ИдПриложения», например NVIDIACorp.NVIDIAControlPanel_56jybvy8sckqj!NVIDIACorp.NVIDIAControlPanel.</summary>
    private static string FindAumid(string packageName)
    {
        try
        {
            using var root = Registry.CurrentUser.OpenSubKey(Packages);
            // полное имя пакета: Имя_Версия_Архитектура_Ресурс_ИздательИд
            var full = root?.GetSubKeyNames()
                .Where(n => n.StartsWith(packageName + "_", StringComparison.OrdinalIgnoreCase))
                .OrderByDescending(n => n, StringComparer.OrdinalIgnoreCase)
                .FirstOrDefault();
            if (full == null) return null;
            var parts = full.Split('_');
            var family = parts[0] + "_" + parts[^1];
            using var pkg = root.OpenSubKey(full);
            var apps = pkg?.GetSubKeyNames() ?? Array.Empty<string>();
            var app = apps.FirstOrDefault(a => a.Equals(packageName, StringComparison.OrdinalIgnoreCase))
                      ?? apps.FirstOrDefault(a => a.Equals("App", StringComparison.OrdinalIgnoreCase))
                      ?? apps.FirstOrDefault()
                      ?? packageName;
            return family + "!" + app;
        }
        catch (Exception ex) { Log.Write("магазин: " + ex.Message); return null; }
    }

    public static bool Activate(string aumid)
    {
        try
        {
            var mgr = (IApplicationActivationManager)new ApplicationActivationManager();
            mgr.ActivateApplication(aumid, null, 0, out _);
            Log.Write("магазин: запущено " + aumid);
            return true;
        }
        catch (Exception ex) { Log.Write("магазин: " + aumid + ": " + ex.Message); return false; }
    }

    private static bool Explorer(string aumid)
    {
        try
        {
            System.Diagnostics.Process.Start(new System.Diagnostics.ProcessStartInfo("explorer.exe", @"shell:AppsFolder\" + aumid) { UseShellExecute = true });
            return true;
        }
        catch { return false; }
    }

    [ComImport, Guid("2e941141-7f97-4756-ba1d-9decde894a3d"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
    private interface IApplicationActivationManager
    {
        void ActivateApplication([MarshalAs(UnmanagedType.LPWStr)] string appUserModelId,
            [MarshalAs(UnmanagedType.LPWStr)] string arguments, int options, out uint processId);
    }

    [ComImport, Guid("45BA127D-10A8-46EA-8AB7-56EA9078943C")]
    private class ApplicationActivationManager { }
}
