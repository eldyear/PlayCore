using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Runtime.InteropServices;
using System.Security.Principal;
using System.Windows;
using Microsoft.Win32;

namespace Club.Shell;

/// <summary>
/// Установка/откат киоск-режима:
/// - замена оболочки Windows на агента;
/// - отключение Диспетчера задач и прочих комбинаций;
/// - регистрация службы-сторожа.
/// </summary>
public static class Installer
{
    private const string ServiceName = "GCAgentWatchdog";
    private const string WinlogonKey = @"Software\Microsoft\Windows NT\CurrentVersion\Winlogon";

    [DllImport("wtsapi32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern bool WTSQuerySessionInformation(IntPtr server, int session, int infoClass, out IntPtr buffer, out int bytes);
    [DllImport("wtsapi32.dll")] private static extern void WTSFreeMemory(IntPtr p);

    private static bool RequireAdmin()
    {
        using var id = WindowsIdentity.GetCurrent();
        if (new WindowsPrincipal(id).IsInRole(WindowsBuiltInRole.Administrator)) return true;
        MessageBox.Show("Запустите эту команду от имени администратора.", "Vexel", MessageBoxButton.OK, MessageBoxImage.Warning);
        return false;
    }

    /// <summary>
    /// Реестр пользователя, который сейчас за ПК. При запуске «от администратора» под чужим
    /// паролем HKEY_CURRENT_USER принадлежит администратору — киоск установился бы ему.
    /// </summary>
    private static RegistryKey KioskUser(out string name)
    {
        name = SessionInfo(7) + "\\" + SessionInfo(5); // домен, имя
        try
        {
            var sid = new NTAccount(name).Translate(typeof(SecurityIdentifier)).Value;
            var key = Registry.Users.OpenSubKey(sid, writable: true);
            if (key != null) return key;
        }
        catch (Exception ex) { Log.Write("установка: " + ex.Message); }
        name = Environment.UserName;
        return Registry.CurrentUser;
    }

    private static string SessionInfo(int infoClass)
    {
        if (!WTSQuerySessionInformation(IntPtr.Zero, -1, infoClass, out var p, out _)) return "";
        try { return Marshal.PtrToStringUni(p); }
        finally { WTSFreeMemory(p); }
    }

    public static void Install(string shellExe)
    {
        if (!RequireAdmin()) return;

        // без аварийного пароля из киоска не выйти, пока нет связи с сервером, — не ставим
        var cfgPath = Path.Combine(Path.GetDirectoryName(shellExe) ?? AppContext.BaseDirectory, "agent.json");
        if (!File.Exists(cfgPath))
        {
            MessageBox.Show("Рядом с ClubShell.exe нет agent.json. Скачайте его в панели: Компьютеры → «Подключить».",
                "Vexel — установка", MessageBoxButton.OK, MessageBoxImage.Warning);
            return;
        }
        if (string.IsNullOrWhiteSpace(Club.Core.AgentConfig.Load(cfgPath).LocalAdminPassword))
        {
            MessageBox.Show("В agent.json не задан аварийный пароль (local_admin_password).\n\n" +
                "Без него из лаунчера не выйти, пока нет связи с сервером. Впишите пароль в файл " +
                "(не начинающийся с CHANGE_ME) и запустите установку снова.",
                "Vexel — установка", MessageBoxButton.OK, MessageBoxImage.Warning);
            return;
        }

        using var user = KioskUser(out var userName);
        var serviceExe = Path.Combine(AppContext.BaseDirectory, "ClubAgent.Service.exe");
        var messages = new List<string>();

        // 1) замена оболочки
        try
        {
            using var winlogon = user.CreateSubKey(WinlogonKey);
            winlogon.SetValue("Shell", $"\"{shellExe}\"");
            messages.Add("[+] Оболочка заменена для пользователя " + userName);
        }
        catch (Exception ex) { messages.Add("[!] Ошибка замены оболочки: " + ex.Message); }

        // 2) отключить Диспетчер задач и прочее
        try
        {
            using var sys = user.CreateSubKey(@"Software\Microsoft\Windows\CurrentVersion\Policies\System");
            sys.SetValue("DisableTaskMgr", 1, RegistryValueKind.DWord);
            sys.SetValue("DisableLockWorkstation", 1, RegistryValueKind.DWord);
            sys.SetValue("DisableChangePassword", 1, RegistryValueKind.DWord);

            using var explorer = user.CreateSubKey(@"Software\Microsoft\Windows\CurrentVersion\Policies\Explorer");
            explorer.SetValue("NoLogoff", 1, RegistryValueKind.DWord);

            messages.Add("[+] Диспетчер задач отключён");
        }
        catch (Exception ex) { messages.Add("[!] Ошибка отключения диспетчера: " + ex.Message); }

        // 3) служба-сторож (нужны права администратора)
        try
        {
            RunSc("stop " + ServiceName, throwOnError: false);   // переустановка поверх старой
            RunSc("delete " + ServiceName, throwOnError: false);
            // кавычки внутри binPath обязательны для путей с пробелами
            RunSc($"create {ServiceName} binPath= \"\\\"{serviceExe}\\\"\" start= auto");
            RunSc($"failure {ServiceName} reset= 60 actions= restart/5000", throwOnError: false);
            messages.Add("[+] Служба-сторож установлена");
        }
        catch (Exception ex)
        {
            messages.Add("[!] Служба не установлена (запустите -install от администратора): " + ex.Message);
        }

        messages.Add("");
        messages.Add("Готово. Перезайдите в систему или перезагрузите ПК.");
        MessageBox.Show(string.Join("\n", messages), "Vexel — установка", MessageBoxButton.OK, MessageBoxImage.Information);
    }

    public static void Uninstall()
    {
        if (!RequireAdmin()) return;
        using var user = KioskUser(out _);
        var messages = new List<string>();

        try
        {
            using var winlogon = user.CreateSubKey(WinlogonKey);
            winlogon.DeleteValue("Shell", throwOnMissingValue: false); // снова общая оболочка Windows

            using var sys = user.CreateSubKey(@"Software\Microsoft\Windows\CurrentVersion\Policies\System");
            sys.SetValue("DisableTaskMgr", 0, RegistryValueKind.DWord);
            sys.SetValue("DisableLockWorkstation", 0, RegistryValueKind.DWord);
            sys.SetValue("DisableChangePassword", 0, RegistryValueKind.DWord);

            using var explorer = user.CreateSubKey(@"Software\Microsoft\Windows\CurrentVersion\Policies\Explorer");
            explorer.SetValue("NoLogoff", 0, RegistryValueKind.DWord);

            messages.Add("[+] Оболочка и Диспетчер задач восстановлены");
        }
        catch (Exception ex) { messages.Add("[!] Ошибка отката: " + ex.Message); }

        try
        {
            RunSc("stop " + ServiceName, throwOnError: false); // служба может быть уже остановлена
            RunSc("delete " + ServiceName);
            messages.Add("[+] Служба-сторож удалена");
        }
        catch (Exception ex)
        {
            messages.Add("[!] Служба не удалена: " + ex.Message);
        }

        messages.Add("");
        messages.Add("Готово.");
        MessageBox.Show(string.Join("\n", messages), "Vexel — откат", MessageBoxButton.OK, MessageBoxImage.Information);
    }

    private static void RunSc(string arguments, bool throwOnError = true)
    {
        var scExe = Path.Combine(Environment.SystemDirectory, "sc.exe");
        var psi = new ProcessStartInfo(scExe, arguments)
        {
            UseShellExecute = false,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
            CreateNoWindow = true
        };
        using var p = Process.Start(psi);
        var output = p.StandardOutput.ReadToEnd() + p.StandardError.ReadToEnd();
        p.WaitForExit();
        if (p.ExitCode != 0 && throwOnError)
            throw new InvalidOperationException($"sc {arguments} → код {p.ExitCode}: {output.Trim()}");
    }
}
