using System;
using System.Threading;
using System.Windows;

namespace Club.Shell;

public partial class App : Application
{
    private Mutex _mutex;

    protected override void OnStartup(StartupEventArgs e)
    {
        // режимы установки/отката — без запуска окна
        var exePath = Environment.ProcessPath ?? "";
        var quiet = e.Args.Contains("-quiet");
        if (e.Args.Contains("-install")) { Shutdown(Installer.Install(exePath, quiet)); return; }
        if (e.Args.Contains("-uninstall")) { Shutdown(Installer.Uninstall(quiet)); return; }
        if (e.Args.Contains("-setup"))
        {
            if (!Installer.IsAdmin())
            {
                // из меню «Пуск» запускают без прав: просим их и начинаем заново
                try { System.Diagnostics.Process.Start(new System.Diagnostics.ProcessStartInfo(exePath, "-setup") { UseShellExecute = true, Verb = "runas" }); }
                catch { }
                Shutdown(2);
                return;
            }
            StartupUri = new Uri("SetupWindow.xaml", UriKind.Relative);
            base.OnStartup(e);
            return;
        }

        // только один экземпляр агента
        _mutex = new Mutex(true, "Local\\GCAgent_SingleInstance", out bool createdNew);
        if (!createdNew)
        {
            Shutdown();
            return;
        }

        // ловим необработанные исключения и пишем в лог
        DispatcherUnhandledException += (s, ex) =>
        {
            Log.Write("UI EXCEPTION: " + ex.Exception);
            ex.Handled = true; // не роняем приложение — показываем, что пошло не так
        };
        AppDomain.CurrentDomain.UnhandledException += (s, ex) =>
        {
            Log.Write("UNHANDLED: " + ex.ExceptionObject);
        };

        base.OnStartup(e);
    }
}
