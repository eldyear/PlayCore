using System.ComponentModel;
using System.IO;
using System.Windows;
using System.Windows.Input;
using Club.Core;

namespace Club.Shell;

/// <summary>
/// Мастер после установки файлов (ClubShell.exe -setup; его запускает VexelSetup.exe).
/// Адрес сервера → код из 6 цифр, который вводят в панели → включение киоска.
/// Код выхода: 0 — киоск включён, 2 — закрыли раньше.
/// </summary>
public partial class SetupWindow : Window
{
    private readonly string _shellExe = Environment.ProcessPath ?? "";
    private string ConfigFile => Path.Combine(Path.GetDirectoryName(_shellExe) ?? AppContext.BaseDirectory, "agent.json");
    private CancellationTokenSource _wait;
    private bool _busy;

    public SetupWindow() => InitializeComponent();

    private void Window_Loaded(object sender, RoutedEventArgs e)
    {
        Application.Current.ShutdownMode = ShutdownMode.OnExplicitShutdown;
        // agent.json лежал рядом с установщиком (флешка) — он главнее прежнего
        var args = Environment.GetCommandLineArgs();
        var i = Array.IndexOf(args, "-from");
        if (i > 0 && i + 1 < args.Length && File.Exists(args[i + 1]) && TakeFile(args[i + 1])) return;

        var cfg = AgentConfig.Load(ConfigFile);
        if (File.Exists(ConfigFile) && Pairing.Problem(cfg) == null) { ShowKiosk(cfg, null); return; }
        AddressBox.Text = cfg.ServerUrl ?? "";
        ExitPasswordBox.Text = cfg.LocalAdminPassword ?? "";
        Show(AddressStep);
        AddressBox.Focus();
    }

    private void Show(UIElement step)
    {
        foreach (var s in new UIElement[] { AddressStep, CodeStep, KioskStep, DoneStep })
            s.Visibility = s == step ? Visibility.Visible : Visibility.Collapsed;
        Error(null);
    }

    private void Error(string text)
    {
        ErrorText.Text = text ?? "";
        ErrorBar.Visibility = string.IsNullOrEmpty(text) ? Visibility.Collapsed : Visibility.Visible;
    }

    private void Field_KeyDown(object sender, KeyEventArgs e)
    {
        if (e.Key == Key.Enter) Code_Click(sender, e);
    }

    private async void Code_Click(object sender, RoutedEventArgs e)
    {
        if (_busy) return;
        var password = ExitPasswordBox.Text.Trim();
        if (Pairing.PasswordProblem(password) is string bad) { Error(bad); return; }
        _busy = true;
        CodeButton.Content = "Ищем сервер…";
        Error(null);
        _wait = new CancellationTokenSource();
        var ct = _wait.Token;
        try
        {
            var p = new Pairing(Environment.MachineName);
            await p.FindServerAsync(AddressBox.Text, ct);
            await p.StartAsync(ct);
            Show(CodeStep);
            Pairing.Place place = null;
            while (place == null)
            {
                CodeText.Text = p.Code[..3] + " " + p.Code[3..];
                await Task.Delay(2000, ct);
                try
                {
                    place = await p.PollAsync(ct);
                    CodeState.Text = "Ждём подтверждения…";
                }
                catch (Exception ex) when (!ct.IsCancellationRequested && ex is System.Net.Http.HttpRequestException or TaskCanceledException)
                {
                    ct.ThrowIfCancellationRequested();
                    CodeState.Text = "Нет связи с сервером, пробуем снова…";
                }
            }
            Pairing.Save(ConfigFile, p.Server, place, password);
            Log.Write("настройка: подключён как " + place.Name);
            ShowKiosk(AgentConfig.Load(ConfigFile), place.Name);
        }
        catch (OperationCanceledException) { }
        catch (Exception ex)
        {
            Log.Write("настройка: " + ex);
            Show(AddressStep);
            Error(ex is InvalidOperationException ? ex.Message : "Не получилось: " + ex.Message);
        }
        finally
        {
            _busy = false;
            CodeButton.Content = "Получить код";
        }
    }

    private void File_Click(object sender, RoutedEventArgs e)
    {
        if (_busy) return;
        var d = new Microsoft.Win32.OpenFileDialog { Filter = "agent.json|*.json", Title = "Файл agent.json из панели" };
        if (d.ShowDialog(this) == true) TakeFile(d.FileName);
    }

    private bool TakeFile(string file)
    {
        var cfg = AgentConfig.Load(file);
        var problem = Pairing.Problem(cfg);
        try
        {
            if (problem == null && !string.Equals(Path.GetFullPath(file), Path.GetFullPath(ConfigFile), StringComparison.OrdinalIgnoreCase))
                File.Copy(file, ConfigFile, overwrite: true);
        }
        catch (Exception ex) { problem = "Не удалось скопировать файл: " + ex.Message; }
        if (problem == null) { ShowKiosk(cfg, null); return true; }
        Show(AddressStep);
        Error(problem);
        return problem == null;
    }

    private void ShowKiosk(AgentConfig cfg, string name)
    {
        KioskTitle.Text = name != null ? "Это место — " + name : "Компьютер подключён";
        KioskText.Text = (cfg.ByMac ? "Общий образ: какое это место, сервер определит по MAC-адресу. " : "") +
            "Vexel включится для учётной записи «" + Installer.KioskUserName() + "»: после входа вместо рабочего стола откроется лаунчер. " +
            "Если играть будут под другой учётной записью, войдите под ней и запустите «Настройка Vexel» из меню «Пуск».";
        Show(KioskStep);
    }

    private async void Kiosk_Click(object sender, RoutedEventArgs e)
    {
        if (_busy) return;
        _busy = true;
        KioskButton.Content = "Включаем…";
        Error(null);
        var report = "";
        var ok = await Task.Run(() => Installer.Apply(_shellExe, out report));
        Log.Write("установка: " + report);
        _busy = false;
        KioskButton.Content = "Включить Vexel";
        if (!ok) { Error(report); return; }
        DoneText.Text = report + " Лаунчер откроется после перезагрузки.";
        Show(DoneStep);
    }

    private void Back_Click(object sender, RoutedEventArgs e)
    {
        if (_busy && CodeStep.Visibility != Visibility.Visible) return;
        _wait?.Cancel();
        var cfg = AgentConfig.Load(ConfigFile);
        if (AddressBox.Text == "") AddressBox.Text = cfg.ServerUrl ?? "";
        if (ExitPasswordBox.Text == "") ExitPasswordBox.Text = cfg.LocalAdminPassword ?? "";
        Show(AddressStep);
    }

    private void Reboot_Click(object sender, RoutedEventArgs e)
    {
        try { System.Diagnostics.Process.Start(new System.Diagnostics.ProcessStartInfo("shutdown.exe", "/r /t 3") { UseShellExecute = false, CreateNoWindow = true }); }
        catch (Exception ex) { Error("Перезагрузите компьютер сами: " + ex.Message); return; }
        Close();
    }

    private void Later_Click(object sender, RoutedEventArgs e) => Close();

    private void Window_Closing(object sender, CancelEventArgs e)
    {
        if (KioskButton.Content as string == "Включаем…") { e.Cancel = true; return; }
        _wait?.Cancel();
        Application.Current.Shutdown(DoneStep.Visibility == Visibility.Visible ? 0 : 2);
    }
}
