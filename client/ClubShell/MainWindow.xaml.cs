using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Runtime.InteropServices;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Interop;
using System.Windows.Media;
using System.Windows.Media.Imaging;
using Club.Core;

namespace Club.Shell;

public partial class MainWindow : Window
{
    // --- P/Invoke ---
    [DllImport("user32.dll")] private static extern bool RegisterHotKey(IntPtr hWnd, int id, uint fsModifiers, uint vk);
    [DllImport("user32.dll")] private static extern bool UnregisterHotKey(IntPtr hWnd, int id);
    [DllImport("user32.dll")] private static extern IntPtr GetForegroundWindow();
    [DllImport("user32.dll")] private static extern bool AllowSetForegroundWindow(int processId);
    [DllImport("user32.dll")] private static extern bool IsHungAppWindow(IntPtr hWnd);
    [DllImport("user32.dll")] private static extern bool IsWindow(IntPtr hWnd);
    [DllImport("gdi32.dll")] private static extern bool DeleteObject(IntPtr hObject);
    [DllImport("user32.dll")] private static extern int GetKeyboardLayoutList(int nBuff, [Out] IntPtr[] lpList);
    [DllImport("user32.dll")] private static extern IntPtr ActivateKeyboardLayout(IntPtr hkl, uint flags);
    [DllImport("user32.dll")] private static extern IntPtr GetKeyboardLayout(uint idThread);
    [DllImport("user32.dll")] private static extern uint GetWindowThreadProcessId(IntPtr hWnd, IntPtr pid);
    [DllImport("user32.dll")] private static extern int GetKeyboardLayoutName(StringBuilder pwszKLID);

    private const uint MOD_CONTROL = 0x0002, MOD_SHIFT = 0x0004, MOD_NOREPEAT = 0x4000;
    private const uint VK_F12 = 0x7B;
    private const int WM_HOTKEY = 0x0312;
    private const int HOTKEY_EXIT = 1;
    private const uint KLF_ACTIVATE = 0x00000001;

    // --- Перехват Alt+Tab ---
    [DllImport("user32.dll", SetLastError = true)]
    private static extern IntPtr SetWindowsHookEx(int idHook, LowLevelKeyboardProc lpfn, IntPtr hMod, uint dwThreadId);
    [DllImport("user32.dll", SetLastError = true)]
    private static extern bool UnhookWindowsHookEx(IntPtr hhk);
    [DllImport("user32.dll")]
    private static extern IntPtr CallNextHookEx(IntPtr hhk, int nCode, IntPtr wParam, IntPtr lParam);
    [DllImport("user32.dll")]
    private static extern short GetAsyncKeyState(int vKey);
    private delegate IntPtr LowLevelKeyboardProc(int nCode, IntPtr wParam, IntPtr lParam);

    // --- Перечисление окон ---
    [DllImport("user32.dll")] private static extern bool EnumWindows(EnumWindowsProc lpEnumFunc, IntPtr lParam);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] private static extern int GetWindowText(IntPtr hWnd, StringBuilder text, int count);
    [DllImport("user32.dll")] private static extern bool IsWindowVisible(IntPtr hWnd);
    [DllImport("user32.dll")] private static extern uint GetWindowThreadProcessId(IntPtr hWnd, out uint pid);
    [DllImport("user32.dll")] private static extern int GetWindowLong(IntPtr hWnd, int nIndex);
    [DllImport("user32.dll")] private static extern bool SetForegroundWindow(IntPtr hWnd);
    [DllImport("user32.dll")] private static extern bool BringWindowToTop(IntPtr hWnd);
    [DllImport("user32.dll")] private static extern bool SetWindowPos(IntPtr hWnd, IntPtr hWndInsertAfter, int X, int Y, int cx, int cy, uint uFlags);
    [DllImport("kernel32.dll")] private static extern uint GetCurrentThreadId();
    [DllImport("user32.dll")] private static extern bool AttachThreadInput(uint idAttach, uint idAttachTo, bool fAttach);
    [DllImport("user32.dll")] private static extern bool ShowWindow(IntPtr hWnd, int nCmdShow);
    [DllImport("user32.dll")] private static extern bool ShowWindowAsync(IntPtr hWnd, int nCmdShow);
    [DllImport("user32.dll")] private static extern bool IsIconic(IntPtr hWnd);
    [DllImport("user32.dll")] private static extern IntPtr SendMessage(IntPtr hWnd, uint msg, IntPtr wParam, IntPtr lParam);
    [DllImport("user32.dll", EntryPoint = "GetClassLongPtr")] private static extern IntPtr GetClassLongPtr(IntPtr hWnd, int nIndex);
    private delegate bool EnumWindowsProc(IntPtr hWnd, IntPtr lParam);

    private const int WH_KEYBOARD_LL = 13;
    private const int VK_TAB = 0x09;
    private const int VK_MENU = 0x12;
    private const int VK_LMENU = 0xA4;
    private const int VK_RMENU = 0xA5;
    private const int VK_LSHIFT = 0xA0;
    private const int VK_RSHIFT = 0xA1;
    private const int WM_KEYDOWN = 0x0100;
    private const int WM_SYSKEYDOWN = 0x0104;
    private const int WM_KEYUP = 0x0101;
    private const int WM_SYSKEYUP = 0x0105;
    private const int GWL_EXSTYLE = -20;
    private const int WS_EX_TOOLWINDOW = 0x00000080;
    private const int SW_RESTORE = 9;
    private const int SW_SHOW = 5;
    private const int SW_FORCEMINIMIZE = 11;
    private const uint SWP_NOSIZE = 0x0001;
    private const uint SWP_NOMOVE = 0x0002;
    private static readonly IntPtr HWND_TOP = new IntPtr(0);
    private static readonly IntPtr HWND_TOPMOST = new IntPtr(-1);
    private const int VK_LWIN = 0x5B, VK_RWIN = 0x5C, VK_ESCAPE = 0x1B;
    private const uint WM_GETICON = 0x007F;
    private const int GCL_HICON = -14;
    private const int GCL_HICONSM = -34;

    private AgentConfig _cfg;
    private ServerClient _client;
    private SteamDetector _steam;
    private CancellationTokenSource _cts;
    private AgentStatus _status = new();
    private readonly SessionClock _clock = new();
    private bool _online;
    private string _identTitle, _identHint; // общий образ: почему ПК ещё не узнан (null — узнан или режим обычный)
    private bool _pwMode;
    private bool _lastNotified;
    private HwndSource _hwndSource;
    private System.Windows.Threading.DispatcherTimer _timer;
    private long _bgVersion = -1;
    private bool _hardwareBusy;
    private long _nextHardwareAt;
    private bool _launching;
    private bool _maintenance;
    private bool _wasPaused;
    private bool _kiosk; // оболочка Windows заменена на лаунчер
    private bool _lastShellOk = true;

    private IntPtr _hook;
    private LowLevelKeyboardProc _hookProc;
    private bool _switcherVisible;
    private List<WinInfo> _windows;
    private int _selIndex;
    private bool _switcherPrevTopmost;

    public MainWindow()
    {
        InitializeComponent();
        VersionText.Text = "Vexel " + AppVersion.Current;
    }

    protected override void OnSourceInitialized(EventArgs e)
    {
        base.OnSourceInitialized(e);
        _hwndSource = (HwndSource)PresentationSource.FromVisual(this);
        _hwndSource.AddHook(WndProc);
        var hwnd = new WindowInteropHelper(this).Handle;
        RegisterHotKey(hwnd, HOTKEY_EXIT, MOD_CONTROL | MOD_SHIFT | MOD_NOREPEAT, VK_F12);
        InstallAltTabHook();
    }

    protected override void OnClosed(EventArgs e)
    {
        var hwnd = new WindowInteropHelper(this).Handle;
        UnregisterHotKey(hwnd, HOTKEY_EXIT);
        UninstallAltTabHook();
        _cts?.Cancel();
        base.OnClosed(e);
    }

    protected override void OnClosing(System.ComponentModel.CancelEventArgs e)
    {
        // Alt+F4 и крестик не должны закрывать киоск — выход только через пароль администратора
        e.Cancel = true;
        base.OnClosing(e);
    }

    private IntPtr WndProc(IntPtr hwnd, int msg, IntPtr wParam, IntPtr lParam, ref bool handled)
    {
        if (msg == WM_HOTKEY && wParam.ToInt32() == HOTKEY_EXIT)
        {
            if (_maintenance) LeaveMaintenance(); // возврат в киоск пароля не требует
            else OpenPassword();
            handled = true;
        }
        return IntPtr.Zero;
    }

    private async void Window_Loaded(object sender, RoutedEventArgs e)
    {
        try
        {
            Log.Write("запуск агента " + AppVersion.Current + "...");
            Log.Write("отрисовка: уровень " + (System.Windows.Media.RenderCapability.Tier >> 16) + (TimeFill.Lite ? " — без видеокарты или анимации выключены, анимации заливки отключены" : ""));
            StartTimer(); // первым делом: таймер подаёт сторожу признак жизни
            _kiosk = IsShellReplaced();
            // без Проводника автозагрузка Windows не выполняется (Tailscale и т. п.) — запускаем её сами
            if (_kiosk) _ = Task.Run(Autostart.RunOnce);
            _cfg = AgentConfig.Load(ConfigPath());
            Log.Write("конфиг: " + ConfigPath() +
                      " | сервер=" + (_cfg.ServerUrl ?? "") +
                      " | пк=" + (_cfg.ByMac ? "по MAC" : _cfg.PcId.ToString()) +
                      " | локальный пароль=" + (string.IsNullOrEmpty(_cfg.LocalAdminPassword) ? "НЕ задан" : "задан"));
            _client = new ServerClient(_cfg);
            _steam = new SteamDetector(SteamDetector.DefaultSteamRoot());

            LoadGames();
            _cts = new CancellationTokenSource();
            UpdateLangLabel();
            InputLanguageManager.Current.InputLanguageChanged += (s, a) => UpdateLangLabel(); // Alt+Shift, Win+Пробел
            UpdateNetStatus();
            UpdateVolumeSlider();
            _ = LoadBackgroundAsync();
            // Откладываем ресурсоёмкую проверку железа (PowerShell+WMI),
            // чтобы не грузить ПК сразу после входа в систему.
            var _nowSec = DateTimeOffset.UtcNow.ToUnixTimeSeconds();
            _nextHardwareAt = _nowSec + 20;
            MouseSettings.Remember(force: false);
            Log.Write("агент запущен, ПК #" + _cfg.PcId + ", сервер " + _cfg.ServerUrl);
            _started = true;
            await PollLoopAsync();
        }
        catch (Exception ex)
        {
            Log.Write("ОШИБКА СТАРТА: " + ex);
            ShowStartupError(ex.Message);
        }
    }

    private void StartTimer()
    {
        _timer = new System.Windows.Threading.DispatcherTimer { Interval = TimeSpan.FromSeconds(1) };
        _timer.Tick += (s, e) => UpdateTimer();
        _timer.Start();
    }

    private static readonly string HeartbeatFile = Heartbeat.DefaultPath();
    private bool _started; // окно и настройки загрузились: после обновления сторож ждёт именно этого

    private static long NowMs => Environment.TickCount64;

    private void UpdateTimer()
    {
        Heartbeat.Write(HeartbeatFile, _started);
        try
        {
            RefreshScreen();
            UpdateTimePlate();
            ClockText.Text = DateTime.Now.ToString("HH:mm");
            UpdateNetStatus();
            NotifyLowTime();
        }
        catch { }
    }

    private void UpdateTimePlate()
    {
        long left = _clock.Remaining(NowMs), played = _clock.Elapsed(NowMs);
        SidebarTimer.Text = FormatTime(_status.SessionOpen ? played : left);
        TimePlate.Share = _status.SessionOpen ? 1 : (double)left / Math.Max(1, left + played);
        // время на исходе — горит вся плашка, как на карте у администратора
        var low = !_status.SessionOpen && left <= _cfg.LowThresholdMinutes * 60;
        if (low) TimePlate.Share = 1;
        TimePlate.Fill = (Brush)FindResource(low ? "Warn" : "Play");
    }

    private void NotifyLowTime()
    {
        var left = _clock.Remaining(NowMs);
        var low = left > 0 && left <= _cfg.LowThresholdMinutes * 60;
        if (low && !_lastNotified)
        {
            Toast.Show("Осталось " + (left + 59) / 60 + " мин. Продлить можно у администратора", 8);
            try { System.Media.SystemSounds.Exclamation.Play(); } catch { }
        }
        _lastNotified = low;
    }

    // --- Нижняя панель: язык / интернет / громкость ---

    private void UpdateLangLabel()
    {
        try
        {
            LangBtn.Content = LangCode(CurrentLayoutId());
        }
        catch { LangBtn.Content = "RU"; }
        PwLangBtn.Content = "Раскладка: " + LangBtn.Content;
    }

    private static string CurrentLayoutId()
    {
        var sb = new StringBuilder(16);
        return GetKeyboardLayoutName(sb) > 0 ? sb.ToString() : "00000409";
    }

    private static string LangCode(string klid)
    {
        if (klid.Length < 8) return klid;
        var low = klid.Substring(4, 4).ToLowerInvariant();
        switch (low)
        {
            case "0419": return "RU";
            case "0409": return "EN";
            case "0422": return "UK";
            case "0407": return "DE";
            case "040c": return "FR";
            case "040a": return "ES";
            case "0410": return "IT";
            case "0440": return "KY";
            case "0423": return "BY";
            default: return low.ToUpperInvariant();
        }
    }

    private void LangBtn_Click(object sender, RoutedEventArgs e)
    {
        try
        {
            var n = GetKeyboardLayoutList(0, null);
            if (n <= 0) return;
            var list = new IntPtr[n];
            GetKeyboardLayoutList(n, list);
            var hwnd = new WindowInteropHelper(this).Handle;
            var cur = GetKeyboardLayout(GetWindowThreadProcessId(hwnd, IntPtr.Zero));
            var idx = -1;
            for (var i = 0; i < list.Length; i++)
                if (list[i] == cur) { idx = i; break; }
            idx = (idx + 1) % list.Length;
            ActivateKeyboardLayout(list[idx], KLF_ACTIVATE);
            UpdateLangLabel();
            if (_pwMode) PasswordBox.Focus();
        }
        catch { }
    }

    private void UpdateNetStatus()
    {
        try
        {
            var ok = System.Net.NetworkInformation.NetworkInterface.GetIsNetworkAvailable();
            NetStatus.Visibility = ok ? Visibility.Collapsed : Visibility.Visible;
        }
        catch { }
    }

    private bool _volUpdating;

    private void UpdateVolumeSlider()
    {
        try
        {
            _volUpdating = true;
            VolumeSlider.Value = SystemVolume.Level * 100;
            VolumeMuteBtn.Content = SystemVolume.Muted ? "Без звука" : "Звук";
        }
        catch { } // нет звуковой карты
        finally { _volUpdating = false; }
    }

    private void VolumeMute_Click(object sender, RoutedEventArgs e)
    {
        try { SystemVolume.Muted = !SystemVolume.Muted; } catch { }
        UpdateVolumeSlider();
    }

    private void VolumeSlider_ValueChanged(object sender, RoutedPropertyChangedEventArgs<double> e)
    {
        if (_volUpdating || !IsLoaded) return;
        try { SystemVolume.Level = VolumeSlider.Value / 100; } catch { }
    }

    private static string FormatTime(long seconds)
    {
        long h = seconds / 3600, m = seconds % 3600 / 60;
        if (h > 0) return m > 0 ? $"{h} ч {m:00}" : $"{h} ч";
        return m >= 10 ? $"{m} мин" : $"{m}:{seconds % 60:00}";
    }

    // --- Сайдбар: клиент / гость ---

    private void UpdateSidebar()
    {
        var logged = _status.ClientId > 0 && !string.IsNullOrEmpty(_status.ClientName);
        SidebarTitle.Text = logged ? _status.ClientName : "Гость";
        SidebarTimerLabel.Text = _status.SessionOpen ? "играете" : "осталось";
        SidebarBalance.Text = _status.ClientBalance.ToString("0.##") + " сом";
        SidebarBonus.Text = "бонусы: " + _status.ClientBonusPoints + (string.IsNullOrEmpty(_status.ClientLevel) ? "" : " · " + _status.ClientLevel);
        MoneyRow.Visibility = LogoutBtn.Visibility = TimeShopBtn.Visibility = logged ? Visibility.Visible : Visibility.Collapsed;
        RegisterBtn.Visibility = logged ? Visibility.Collapsed : Visibility.Visible;
    }

    private async Task PollOnceAsync()
    {
        try
        {
            var status = await _client.GetStatusAsync();
            await Dispatcher.InvokeAsync(() => ApplyStatus(status));
        }
        catch { }
    }

    private static void ShowToast(string text) => Toast.Show(text);

    private static string FriendlyError(Exception ex) =>
        ex is System.Net.Http.HttpRequestException { StatusCode: not null } ? ex.Message : "Нет связи с сервером";

    // --- Вход (экран блокировки) / регистрация / выход ---

    private async void LockLoginOk_Click(object sender, RoutedEventArgs e) => await LockLoginAsync();

    private void LockPasswordBox_KeyDown(object sender, KeyEventArgs e)
    {
        if (e.Key == Key.Enter) _ = LockLoginAsync();
    }

    private void RegPasswordBox2_KeyDown(object sender, KeyEventArgs e)
    {
        if (e.Key == Key.Enter) _ = RegisterAsync();
    }

    private async Task LockLoginAsync()
    {
        var login = (LockLoginBox.Text ?? "").Trim();
        var password = LockPasswordBox.Password ?? "";
        if (login.Length == 0) { LockLoginError.Text = "Введите логин"; return; }
        if (password.Length == 0) { LockLoginError.Text = "Введите пароль"; return; }
        try
        {
            var result = await _client.ClientLoginAsync(login, password);
            if (!result.SessionStarted)
            {
                LockLoginError.Text = string.IsNullOrEmpty(result.Message) ? "Недостаточно баланса для входа" : result.Message;
                LockPasswordBox.Password = "";
                return;
            }
            LockLoginError.Text = "";
            LockLoginBox.Text = "";
            LockPasswordBox.Password = "";
            ShowToast("Добро пожаловать, " + result.Client.Name + "!");
            await PollOnceAsync();
        }
        catch (Exception ex)
        {
            LockLoginError.Text = FriendlyError(ex);
            LockPasswordBox.Password = "";
        }
    }

    private void RegisterBtn_Click(object sender, RoutedEventArgs e)
    {
        RegNameBox.Text = "";
        RegPhoneBox.Text = "";
        RegPasswordBox.Password = "";
        RegPasswordBox2.Password = "";
        RegisterError.Text = "";
        RegisterView.Visibility = Visibility.Visible;
        RegNameBox.Focus();
    }

    private void LockRegister_Click(object sender, RoutedEventArgs e)
    {
        RegNameBox.Text = "";
        RegPhoneBox.Text = "";
        RegPasswordBox.Password = "";
        RegPasswordBox2.Password = "";
        RegisterError.Text = "";
        RegisterView.Visibility = Visibility.Visible;
        RegNameBox.Focus();
    }

    private void RegisterCancel_Click(object sender, RoutedEventArgs e)
    {
        RegisterView.Visibility = Visibility.Collapsed;
    }

    private async void RegisterOk_Click(object sender, RoutedEventArgs e) => await RegisterAsync();

    private async Task RegisterAsync()
    {
        var name = (RegNameBox.Text ?? "").Trim();
        var phone = (RegPhoneBox.Text ?? "").Trim();
        var password = RegPasswordBox.Password ?? "";
        var password2 = RegPasswordBox2.Password ?? "";
        if (name.Length == 0) { RegisterError.Text = "Введите имя"; return; }
        if (password.Length == 0) { RegisterError.Text = "Введите пароль"; return; }
        if (password != password2) { RegisterError.Text = "Пароли не совпадают"; return; }
        try
        {
            var client = await _client.ClientRegisterAsync(name, phone, password);
            RegisterError.Text = "";
            RegisterView.Visibility = Visibility.Collapsed;
            RegNameBox.Text = "";
            RegPhoneBox.Text = "";
            RegPasswordBox.Password = "";
            RegPasswordBox2.Password = "";
                ShowToast("Аккаунт создан: " + client.Name);
            await PollOnceAsync();
        }
        catch (Exception ex)
        {
            RegisterError.Text = FriendlyError(ex);
        }
    }

    private async void LogoutBtn_Click(object sender, RoutedEventArgs e)
    {
        try
        {
            var resp = await _client.ClientLogoutAsync();
            double Sum(string k) => resp.TryGetValue(k, out var el) ? el.GetDouble() : 0;
            var text = "Время: " + Sum("charged").ToString("0.##") + " сом";
            if (Sum("refund") > 0) text += " · на баланс возвращено " + Sum("refund").ToString("0.##");
            if (Sum("due") > 0) text += " · доплатите администратору " + Sum("due").ToString("0.##");
            ShowToast(text);
        }
        catch (Exception ex) { ShowToast(FriendlyError(ex)); }
        await PollOnceAsync();
    }

    // --- Кнопки: поесть / попить / вызвать админа ---

    // --- Магазин: категории → товары → покупка/заказ ---

    private List<ProductInfo> _shopProducts = new();
    private string _currentCategory = "";

    private async void ShopBtn_Click(object sender, RoutedEventArgs e) => await OpenShopAsync();

    // --- Покупка времени и пакетов (с баланса или бонусами) ---

    private string _pay = "balance";

    private void ShowPayRow(bool show)
    {
        PayRow.Visibility = show ? Visibility.Visible : Visibility.Collapsed;
        PayBalanceBtn.Content = "Баланс · " + _status.ClientBalance.ToString("0.##");
        PayBonusBtn.Content = "Бонусы · " + _status.ClientBonusPoints;
        PayBalanceBtn.Style = (Style)FindResource(_pay == "balance" ? "MainButton" : "SoftButton");
        PayBonusBtn.Style = (Style)FindResource(_pay == "bonus" ? "MainButton" : "SoftButton");
    }

    private void PayBalance_Click(object sender, RoutedEventArgs e) { _pay = "balance"; ShowPayRow(true); }
    private void PayBonus_Click(object sender, RoutedEventArgs e) { _pay = "bonus"; ShowPayRow(true); }

    private async void TimeShopBtn_Click(object sender, RoutedEventArgs e) => await OpenTimeShopAsync();

    private async Task OpenTimeShopAsync()
    {
        OffersResult r;
        try { r = await _client.GetOffersAsync(); }
        catch (Exception ex) { ShowToast(FriendlyError(ex)); return; }
        _pay = "balance";
        MenuTitle.Text = "Время и пакеты";
        MenuBackBtn.Visibility = Visibility.Collapsed;
        PromoRow.Visibility = Visibility.Visible;
        PromoBox.Text = "";
        ShowPayRow(true);
        var info = new List<string>();
        if (r.Level != null)
        {
            if (r.Level.Name.Length > 0) info.Add("Уровень «" + r.Level.Name + "»");
            if (r.Level.DiscountNow > 0)
                info.Add("скидка " + r.Level.DiscountNow.ToString("0.#") + "%" + (r.Level.DiscountReason.StartsWith("уровень") ? "" : " (" + r.Level.DiscountReason + ")"));
            if (r.Level.Next.Length > 0) info.Add("до «" + r.Level.Next + "» осталось " + (r.Level.NextAt - r.Level.Spent).ToString("0") + " сом");
            if (r.Level.CashbackPercent > 0) info.Add("кэшбэк " + r.Level.CashbackPercent.ToString("0.#") + "% с оплаты на кассе");
        }
        info.Add("Цена уже со скидкой. Пакет заменяет оплату по минутам, время добавляется к текущему.");
        MenuInfo.Text = string.Join(" · ", info);
        MenuInfo.Visibility = Visibility.Visible;
        MenuList.ItemsSource = r.Offers.Select(o => new OfferVm
        {
            TariffId = o.TariffId, Minutes = o.Minutes,
            // у пакета «Ночь» показываем длительность, у «3 часа» она уже в названии
            Name = o.Package && !o.Name.Any(char.IsDigit) ? o.Name + " · " + FormatTime(o.Minutes * 60) : o.Name,
            PriceLabel = o.Price.ToString("0.##") + " сом",
        }).ToList();
        if (r.Offers.Count == 0) ShowToast("Пакетов пока нет — пополнить время можно у администратора");
        MenuView.Visibility = Visibility.Visible;
    }

    private async void PromoApply_Click(object sender, RoutedEventArgs e)
    {
        var code = PromoBox.Text.Trim();
        if (code.Length == 0) return;
        try
        {
            var pts = await _client.ApplyPromoAsync(code);
            PromoBox.Text = "";
            ShowToast("Начислено " + pts + " бонусов");
            await PollOnceAsync();
            ShowPayRow(true);
        }
        catch (Exception ex) { ShowToast(FriendlyError(ex)); }
    }

    private async Task OpenShopAsync()
    {
        _pay = "balance";
        PromoRow.Visibility = Visibility.Collapsed;
        MenuInfo.Visibility = Visibility.Collapsed;
        ShowPayRow(_status.ClientId > 0);
        _shopProducts = await _client.GetProductsAsync();
        foreach (var p in _shopProducts)
            p.Category = string.IsNullOrWhiteSpace(p.Category) ? "Разное" : p.Category.Trim();
        _currentCategory = "";
        ShowCategories();
        MenuView.Visibility = Visibility.Visible;
    }

    private void ShowCategories()
    {
        _currentCategory = "";
        var categories = _shopProducts
            .Select(p => (p.Category ?? "").Trim())
            .Where(c => c.Length > 0)
            .Distinct(StringComparer.OrdinalIgnoreCase)
            .OrderBy(c => c)
            .ToList();
        MenuTitle.Text = "Еда и напитки";
        MenuBackBtn.Visibility = Visibility.Collapsed;
        var items = new List<CategoryVm>();
        foreach (var c in categories)
            items.Add(new CategoryVm { Name = c, PriceLabel = "" });
        if (items.Count == 0)
        {
            // нет категорий — сразу товары
            ShowProducts("");
            return;
        }
        MenuList.ItemsSource = items;
    }

    private void ShowProducts(string category)
    {
        _currentCategory = category;
        MenuTitle.Text = string.IsNullOrEmpty(category) ? "Все товары" : category;
        MenuBackBtn.Visibility = Visibility.Visible;
        IEnumerable<ProductInfo> list = _shopProducts;
        if (!string.IsNullOrEmpty(category))
            list = list.Where(p => string.Equals((p.Category ?? "").Trim(), category, StringComparison.OrdinalIgnoreCase));
        MenuList.ItemsSource = list.Select(p => new ProductVm { Id = p.Id, Name = p.Name, PriceLabel = p.Price.ToString("0.##") + " сом" }).ToList();
    }

    private void MenuBack_Click(object sender, RoutedEventArgs e)
    {
        ShowCategories();
    }

    private void MenuClose_Click(object sender, RoutedEventArgs e)
    {
        MenuView.Visibility = Visibility.Collapsed;
    }

    private async void Product_Click(object sender, RoutedEventArgs e)
    {
        if (sender is not Button b) return;
        // клик по категории — показать товары категории
        if (b.Tag is CategoryVm cat)
        {
            ShowProducts(cat.Name);
            return;
        }
        if (b.Tag is OfferVm offer)
        {
            if (!offer.Armed)
            {
                foreach (var other in (MenuList.ItemsSource as IEnumerable<ProductVm>) ?? Array.Empty<ProductVm>()) other.Armed = false;
                offer.Ask = _pay == "bonus" ? "Купить бонусами: " : "Купить: ";
                offer.Armed = true;
                return;
            }
            MenuView.Visibility = Visibility.Collapsed;
            try
            {
                var resp = await _client.BuyTimeAsync(offer.TariffId, offer.Minutes, _pay);
                var sec = resp.TryGetValue("seconds", out var s) ? s.GetInt64() : 0;
                ShowToast("Куплено: " + FormatTime(sec) + ". Приятной игры!");
                await PollOnceAsync();
            }
            catch (Exception ex) { ShowToast(FriendlyError(ex)); }
            return;
        }
        if (b.Tag is ProductVm vm)
        {
            var loggedIn = _status.ClientId > 0;
            // деньги списываются сразу, поэтому первое нажатие только спрашивает
            if (!vm.Armed)
            {
                foreach (var other in (MenuList.ItemsSource as IEnumerable<ProductVm>) ?? Array.Empty<ProductVm>()) other.Armed = false;
                vm.Ask = !loggedIn ? "Заказать за " : _pay == "bonus" ? "Бонусами " : "Купить за ";
                vm.Armed = true;
                return;
            }
            MenuView.Visibility = Visibility.Collapsed;
            try
            {
                if (loggedIn)
                {
                    // клиент — покупка с баланса
                    var resp = await _client.BuyAsync(vm.Id, 1, _pay);
                    var balance = resp.TryGetValue("balance", out var balEl) ? balEl.GetDouble().ToString("0.##") : "";
                    ShowToast("Куплено: " + vm.Name + (balance.Length > 0 ? " · баланс " + balance + " сом" : ""));
                }
                else
                {
                    // гость — заказ, оплата через кассу
                    await _client.CallAdminAsync("Заказ: " + vm.Name);
                    ShowToast("Заказ отправлен администратору: " + vm.Name);
                }
                await PollOnceAsync();
            }
            catch (Exception ex)
            {
                ShowToast(FriendlyError(ex));
            }
        }
    }

    private async void CallAdminBtn_Click(object sender, RoutedEventArgs e)
    {
        try
        {
            await _client.CallAdminAsync("Вызов администратора");
            ShowToast("Администратор вызван");
        }
        catch
        {
            ShowToast("Не удалось вызвать администратора");
        }
    }

    private async Task LoadBackgroundAsync()
    {
        try
        {
            var bytes = await _client.GetBackgroundAsync();
            await Dispatcher.InvokeAsync(() =>
            {
                BgImage.Source = (bytes != null && bytes.Length > 0) ? BytesToImage(bytes) : null;
            });
        }
        catch
        {
            BgImage.Source = null;
        }
    }

    private static BitmapImage BytesToImage(byte[] bytes)
    {
        var bmp = new BitmapImage();
        bmp.BeginInit();
        bmp.CacheOption = BitmapCacheOption.OnLoad;
        bmp.StreamSource = new MemoryStream(bytes);
        bmp.EndInit();
        bmp.Freeze();
        return bmp;
    }

    private DateTime _windowsReportAt;
    private DateTime _windowsReportSeenAt;

    /// <summary>Служба-сторож переписала windows.json (проверка Windows после переключателя в панели).</summary>
    private bool WindowsReportChanged()
    {
        var now = DateTime.UtcNow;
        if (now - _windowsReportSeenAt < TimeSpan.FromSeconds(30)) return false; // не трогать диск каждую секунду
        _windowsReportSeenAt = now;
        try
        {
            var t = File.GetLastWriteTimeUtc(Path.Combine(AppContext.BaseDirectory, WindowsTuning.FileName));
            if (t == DateTime.FromFileTimeUtc(0) || t == _windowsReportAt) return false;
            var first = _windowsReportAt == default;
            _windowsReportAt = t;
            return !first; // первый раз отчёт и так уходит при запуске
        }
        catch { return false; }
    }

    private async Task SendHardwareAsync()
    {
        if (_hardwareBusy) return;
        _hardwareBusy = true;
        try
        {
            var info = await Task.Run(HardwareReporter.Collect);
            await _client.PostHardwareAsync(info);
            _nextHardwareAt = DateTimeOffset.UtcNow.ToUnixTimeSeconds() + 3600;
        }
        catch (Exception ex)
        {
            Log.Write("hardware: " + ex.Message);
            bool auth = ex is System.Net.Http.HttpRequestException hre && hre.StatusCode == System.Net.HttpStatusCode.Unauthorized;
            if (auth) Log.Write("hardware: НЕВЕРНЫЙ ТОКЕН — проверьте pc_token в agent.json");
            _nextHardwareAt = DateTimeOffset.UtcNow.ToUnixTimeSeconds() + (auth ? 3600 : 600);
        }
        finally
        {
            _hardwareBusy = false;
        }
    }

    private void ShowStartupError(string message)
    {
        _screen = Screen.NoConnection; // чтобы таймер не стёр текст ошибки
        ShowShell(topmost: true);
        LockView.Visibility = Visibility.Visible;
        LauncherView.Visibility = Visibility.Collapsed;
        PasswordView.Visibility = Visibility.Collapsed;
        ShowLockText("", "Лаунчер не запустился", message + "\nПодробности в agent.log", "Warn");
    }

    /// <summary>Каталог exe — надёжнее AppContext.BaseDirectory, когда агент запущен как оболочка.</summary>
    private static string BaseDir()
    {
        var p = Environment.ProcessPath;
        if (!string.IsNullOrEmpty(p))
        {
            var d = Path.GetDirectoryName(p);
            if (!string.IsNullOrEmpty(d)) return d;
        }
        return AppContext.BaseDirectory;
    }

    private static string ConfigPath()
    {
        return Path.Combine(BaseDir(), "agent.json");
    }

    private void LoadGames()
    {
        try
        {
            var list = new List<GameConfig>();

            // 1) Steam
            var steamGames = _steam.Detect();
            list.AddRange(steamGames);

            // 2) ярлыки .lnk из папки games
            var folder = ResolveGamesFolder();
            var lnkCount = 0;
            if (Directory.Exists(folder))
            {
                foreach (var lnk in Directory.GetFiles(folder, "*.lnk"))
                {
                    list.Add(new GameConfig { Name = Path.GetFileNameWithoutExtension(lnk), Command = lnk });
                    lnkCount++;
                }
            }

            // 3) json
            var jsonCount = _cfg.Games?.Count ?? 0;
            if (_cfg.Games != null)
                list.AddRange(_cfg.Games);

            // 4) фильтр нежелательных игр (exclude_games из agent.json)
            if (_cfg.ExcludeGames != null && _cfg.ExcludeGames.Count > 0)
            {
                var ex = new HashSet<string>(_cfg.ExcludeGames, StringComparer.OrdinalIgnoreCase);
                list.RemoveAll(g => ex.Contains(g.Name));
            }

            var seen = new HashSet<string>(StringComparer.OrdinalIgnoreCase);
            var tiles = new List<GameTileViewModel>();
            foreach (var g in list)
            {
                if (string.IsNullOrWhiteSpace(g.Command) || !seen.Add(g.Command)) continue;
                tiles.Add(new GameTileViewModel { Game = g, Icon = IconFor(g) });
            }
            GamesList.ItemsSource = tiles;
            GamesEmpty.Visibility = tiles.Count == 0 ? Visibility.Visible : Visibility.Collapsed;
            _ = LoadCoversAsync(tiles);

            Log.Write($"игры: Steam={steamGames.Count}, папка={folder} (есть={Directory.Exists(folder)}, lnk={lnkCount}), json={jsonCount}, плиток={tiles.Count}");
        }
        catch (Exception ex)
        {
            Log.Write("Ошибка загрузки игр: " + ex);
        }
    }

    /// <summary>
    /// Путь к папке с ярлыками. Относительный путь резолвим от каталога exe,
    /// а не от рабочего каталога (при запуске как оболочка он System32).
    /// </summary>
    private string ResolveGamesFolder()
    {
        var f = _cfg.GamesFolder;
        if (string.IsNullOrEmpty(f))
            return Path.Combine(BaseDir(), "games");
        if (!Path.IsPathRooted(f))
            return Path.Combine(BaseDir(), f);
        return f;
    }

    private async Task LoadCoversAsync(List<GameTileViewModel> tiles)
    {
        foreach (var t in tiles)
        {
            try
            {
                if (t.Game.AppId > 0)
                {
                    var cover = await CoverCache.GetAsync(t.Game.AppId);
                    if (cover != null) t.Cover = cover;
                }
                else
                {
                    // кастомная обложка с сервера — по имени ярлыка (нижний регистр)
                    var name = (t.Game.Name ?? "").Trim().ToLowerInvariant();
                    if (name.Length > 0)
                    {
                        var bytes = await _client.GetCustomCoverAsync(name);
                        if (bytes != null && bytes.Length > 0)
                            t.Cover = BytesToImage(bytes);
                    }
                }
            }
            catch (Exception ex)
            {
                Log.Write("Ошибка обложки '" + t.Game.Name + "': " + ex);
            }
        }
    }

    private static ImageSource IconFor(GameConfig g)
    {
        try
        {
            if (g.Command.StartsWith("steam://", StringComparison.OrdinalIgnoreCase)) return null;
            using var icon = System.Drawing.Icon.ExtractAssociatedIcon(g.Command);
            if (icon == null) return null;
            using var bmp = icon.ToBitmap();
            var hbmp = bmp.GetHbitmap();
            try
            {
                return Imaging.CreateBitmapSourceFromHBitmap(hbmp, IntPtr.Zero, Int32Rect.Empty, BitmapSizeOptions.FromEmptyOptions());
            }
            finally { DeleteObject(hbmp); }
        }
        catch { return null; }
    }

    private async Task PollLoopAsync()
    {
        while (!_cts.IsCancellationRequested)
        {
            // общий образ: пока сервер не сказал, какой это ПК, остальное бессмысленно
            if (_cfg.NeedsIdentity && !await IdentifyAsync())
            {
                await Task.Delay(TimeSpan.FromSeconds(5));
                continue;
            }

            // Статус оболочки: шлём при изменении (открыт/закрыт рабочий стол = explorer)
            try
            {
                bool shellOk = Process.GetProcessesByName("explorer").Length == 0;
                if (shellOk != _lastShellOk)
                {
                    _lastShellOk = shellOk;
                    await _client.PostShellStatusAsync(shellOk);
                }
            }
            catch { }

            // Железо и диски: при старте и раз в час; итог проверки Windows — сразу, как служба его обновила
            if (DateTimeOffset.UtcNow.ToUnixTimeSeconds() >= _nextHardwareAt || WindowsReportChanged())
                _ = SendHardwareAsync();

            AgentStatus status = null;
            try { status = await _client.GetStatusAsync(); }
            catch (System.Net.Http.HttpRequestException ex) when (_cfg.ByMac && ex.StatusCode == System.Net.HttpStatusCode.Unauthorized)
            {
                // отвязали или перепривязали в панели — спросим заново
                Log.Write("токен больше не действует, узнаём ПК по MAC заново");
                _cfg.PcToken = "";
                await Task.Delay(TimeSpan.FromSeconds(3)); // две машины с одним MAC не должны завалить сервер запросами
                continue;
            }
            catch { /* связь потеряна */ }

            _online = status != null;
            try
            {
                if (status != null) await Dispatcher.InvokeAsync(() => ApplyStatus(status));
                else await Dispatcher.InvokeAsync(RefreshScreen);
            }
            catch (Exception ex) { Log.Write("статус: " + ex); } // опрос не должен остановиться

            await Task.Delay(TimeSpan.FromSeconds(Math.Max(1, _cfg.PollSeconds)));
        }
    }

    private async Task<bool> IdentifyAsync()
    {
        string title = null, hint = null;
        var online = true;
        try
        {
            var macs = MacAddresses.Current();
            var mac = await _client.IdentifyAsync(macs, Environment.MachineName);
            if (mac != null)
            {
                title = "Новый компьютер";
                hint = "Администратор: в панели откройте Зал → Компьютеры и привяжите этот компьютер. MAC: " + mac;
            }
        }
        catch (System.Net.Http.HttpRequestException ex) when (ex.StatusCode != null)
        {
            title = "Компьютер не подключён";
            hint = ex.Message;
        }
        catch { online = false; } // нет связи: экран «Нет связи с сервером»

        var known = online && title == null;
        if (title != _identTitle || hint != _identHint || known)
            Log.Write("привязка по MAC: " + (known ? "это ПК #" + _cfg.PcId : online ? title + ". " + hint : "нет связи с сервером"));
        _identTitle = title;
        _identHint = hint;
        _online = online;
        try
        {
            await Dispatcher.InvokeAsync(() =>
            {
                RefreshScreen();
                if (_screen == Screen.Lock) ShowLockStatus();
            });
        }
        catch (Exception ex) { Log.Write("привязка: " + ex); }
        return known;
    }

    private readonly GameCloser _gameCloser = new();
    private DateTime? _gamesSince; // когда начали играть: всё запущенное позже — игры гостя

    /// <summary>Игры прошлого гостя закрываются сами: через несколько минут или когда сел другой.</summary>
    private void CloseOldGames(AgentStatus s)
    {
        var playing = !s.Locked && s.SessionId > 0;
        if (playing) _gamesSince ??= DateTime.Now;
        if (!_gameCloser.Check(s, NowMs)) return;
        var since = _gamesSince ?? DateTime.Now;
        _gamesSince = playing ? DateTime.Now : null;
        Log.Write(playing ? "сел другой игрок — закрываем прошлые игры" : "время закончилось — закрываем игры");
        _ = Task.Run(() => CloseApps(since));
        MouseSettings.Restore();
    }

    private enum Screen { None, Lock, NoConnection, Launcher, Password }
    private Screen _screen = Screen.None;

    private void SetScreen(Screen s)
    {
        if (s == _screen) return; // не перерисовываем, если экран тот же (иначе сбрасывается ввод)
        _screen = s;
        CloseForms(); // форма прошлого экрана не должна закрывать новый
        switch (s)
        {
            case Screen.Lock: RenderLock(); break;
            case Screen.NoConnection: RenderNoConnection(); break;
            case Screen.Launcher: RenderLauncher(); break;
            case Screen.Password: RenderPassword(); break;
        }
    }

    private void CloseForms()
    {
        RegisterView.Visibility = Visibility.Collapsed;
        MenuView.Visibility = Visibility.Collapsed;
        MouseView.Visibility = Visibility.Collapsed;
    }

    private void ApplyStatus(AgentStatus s)
    {
        _status = s;
        _clock.Update(s, NowMs);
        _online = true;
        if (!_maintenance) CloseOldGames(s);
        UpdateSidebar();
        NewsList.ItemsSource = s.Announcements;
        if (_screen == Screen.Lock) ShowLockStatus();

        // фон обновился на сервере — перезагружаем
        if (s.BackgroundVersion != _bgVersion)
        {
            _bgVersion = s.BackgroundVersion;
            _ = LoadBackgroundAsync();
        }

        // выполняем команды сервера
        foreach (var cmd in (s.Commands ?? new List<PendingCommand>()))
        {
            ExecuteCommand(cmd.Kind);
            _ = _client.AckCommandAsync(cmd.Id, "done");
        }

        // сообщения от админа
        if (s.Messages != null && s.Messages.Count > 0)
        {
            ShowMessage(string.Join("\n\n", s.Messages.Select(m => m.Message)));
            foreach (var m in s.Messages)
                _ = _client.AckMessageAsync(m.Id);
        }

        // администратор снял паузу — возвращаем киоск
        if (_maintenance && _wasPaused && !s.Paused) LeaveMaintenance();
        _wasPaused = s.Paused;
        RefreshScreen();
    }

    /// <summary>Единственное место, где решается, что показать. Вызывается каждую секунду.</summary>
    private void RefreshScreen()
    {
        if (_maintenance) return;
        var play = _clock.CanPlay(NowMs);
        SetScreen(_pwMode ? Screen.Password : play ? Screen.Launcher : _online ? Screen.Lock : Screen.NoConnection);
        if (!play || _pwMode) HoldOnTop();
    }

    private int _pushed; // сколько секунд подряд поверх блокировки оказывается чужое окно

    /// <summary>Пока ПК заблокирован, игра или другое окно не должны оказаться поверх.</summary>
    private void HoldOnTop()
    {
        if (_switcherVisible) HideAltTab();
        Topmost = true;
        var hwnd = new WindowInteropHelper(this).Handle;
        var front = GetForegroundWindow();
        if (front == hwnd) { _pushed = 0; return; }
        // полноэкранная игра может раз за разом забирать экран обратно — тогда сворачиваем её
        GetWindowThreadProcessId(front, out uint pid);
        if (front != IntPtr.Zero && pid != Environment.ProcessId && ++_pushed >= 2) ShowWindowAsync(front, SW_FORCEMINIMIZE);
        FocusWindow(hwnd);
        SetWindowPos(hwnd, HWND_TOPMOST, 0, 0, 0, 0, SWP_NOMOVE | SWP_NOSIZE);
        Toast.Raise(); // сообщение администратора видно и на экране блокировки
    }

    private void RenderNoConnection()
    {
        ShowShell(topmost: true);
        LockView.Visibility = Visibility.Visible;
        LauncherView.Visibility = Visibility.Collapsed;
        PasswordView.Visibility = Visibility.Collapsed;
        ShowLockText(_status.PcName, "Нет связи с сервером", "Позовите администратора. Компьютер подключится сам, когда связь вернётся.", "Warn");
        EnterLock();
    }

    /// <summary>Экран блокировки появляется: заливка вырастает из угла, текст въезжает слева.</summary>
    private void EnterLock()
    {
        LockFill.Grow();
        Motion.Slide(LockText, -48, 0, delay: 60);
    }

    /// <summary>Лаунчер появляется: колонка времени въезжает, плитки игр выскакивают волной.</summary>
    private void EnterLauncher()
    {
        Motion.Pop(LauncherView, 0.96, ms: 360);
        GamesList.UpdateLayout();
        for (var i = 0; i < GamesList.Items.Count && i < 30; i++)
            Motion.Pop(GamesList.ItemContainerGenerator.ContainerFromIndex(i) as UIElement, 0.87, 80 + i * 35);
        TimePlate.Grow();
    }

    private void RenderLock()
    {
        ShowShell(topmost: true);
        LockView.Visibility = Visibility.Visible;
        LauncherView.Visibility = Visibility.Collapsed;
        PasswordView.Visibility = Visibility.Collapsed;
        MenuView.Visibility = Visibility.Collapsed;
        ShowLockStatus();
        EnterLock();
        LockLoginBox.Text = "";
        LockPasswordBox.Password = "";
    }

    private void ShowLockStatus()
    {
        if (_identTitle != null) ShowLockText("", _identTitle, _identHint, "Warn");
        else if (_status.Paused) ShowLockText(_status.PcName, "Сеанс на паузе", "Время не идёт. Продолжить можно у администратора.", "Play");
        else if (_status.Booking is { } b)
        {
            var at = DateTimeOffset.FromUnixTimeSeconds(b.StartAt).ToLocalTime().ToString("HH:mm");
            var who = string.IsNullOrEmpty(b.Client) ? "" : " · " + b.Client;
            ShowLockText(_status.PcName, "Забронирован на " + at + who,
                b.ClientId > 0 ? "Если это ваша бронь — войдите в аккаунт. Другие компьютеры свободны, спросите администратора."
                               : "Компьютер ждёт гостя по брони. Выберите другой или спросите администратора.", "Warn", login: b.ClientId > 0);
        }
        else ShowLockText(_status.PcName, "Свободен", "Войдите в аккаунт или попросите администратора включить время.", "Play", login: true);
    }

    // видимость формы входа меняем одним присваиванием: скрыть-и-показать при каждом опросе сервера
    // заново проигрывало бы её появление
    private void ShowLockText(string big, string title, string hint, string fill, bool login = false)
    {
        LockCode.Text = string.IsNullOrEmpty(big) ? Environment.MachineName : big;
        LockTitle.Text = title;
        LockHint.Text = hint;
        LockFill.Fill = (Brush)FindResource(fill);
        LockTextBack.Background = LockFill.Fill;
        Dispatcher.BeginInvoke(SnapLockTextBack, System.Windows.Threading.DispatcherPriority.Loaded);
        LoginPanel.Visibility = login ? Visibility.Visible : Visibility.Collapsed;
    }

    /// <summary>Блок под текстом блокировки — целое число клеток сетки заливки, начиная с клетки (2, 2).</summary>
    private void SnapLockTextBack()
    {
        double step = LockFill.CellStep, x0 = LockTextBack.Margin.Left, y0 = LockTextBack.Margin.Top;
        if (step <= 0 || LockText.ActualWidth <= 0) return;
        double right = LockText.Margin.Left + LockText.ActualWidth + 18, bottom = LockText.Margin.Top + LockText.ActualHeight + 14;
        LockTextBack.Width = Math.Ceiling((right - x0) / step) * step - LockFill.CellGap;
        LockTextBack.Height = Math.Ceiling((bottom - y0) / step) * step - LockFill.CellGap;
    }

    private void RenderLauncher()
    {
        ShowShell(topmost: false);
        LockView.Visibility = Visibility.Collapsed;
        LauncherView.Visibility = Visibility.Visible;
        PasswordView.Visibility = Visibility.Collapsed;
        FooterInfo.Text = _status.PcName;
        UpdateTimePlate(); // иначе до следующего тика таймера висит время прошлого сеанса
        EnterLauncher();
    }

    private void RenderPassword()
    {
        ShowShell(topmost: true);
        LockView.Visibility = Visibility.Collapsed;
        LauncherView.Visibility = Visibility.Collapsed;
        PasswordView.Visibility = Visibility.Visible;
    }

    private void ShowShell(bool topmost)
    {
        if (topmost)
        {
            if (!Topmost) Topmost = true;
            if (WindowState != WindowState.Maximized) WindowState = WindowState.Maximized;
        }
        else
        {
            if (Topmost) Topmost = false; // чтобы полноэкранная игра была поверх лаунчера
        }
    }

    private const string OfflineError = "Нет связи с сервером", WrongPasswordError = "Неверный логин или пароль";

    private void OpenPassword()
    {
        _pwMode = true;
        UpdateLangLabel();
        PasswordError.Text = _online ? "" : "Нет связи с сервером: введите аварийный пароль";
        PasswordBox.Clear();
        SetScreen(Screen.Password);
        PasswordBox.Focus();
    }

    private void CancelPassword()
    {
        if (!_pwMode) return;
        _pwMode = false;
        PasswordError.Text = "";
        PasswordBox.Clear();
        RefreshScreen();
    }

    private void PasswordView_MouseDown(object sender, System.Windows.Input.MouseButtonEventArgs e) => CancelPassword();

    private void PasswordForm_MouseDown(object sender, System.Windows.Input.MouseButtonEventArgs e) => e.Handled = true;

    private void Window_PreviewKeyDown(object sender, System.Windows.Input.KeyEventArgs e)
    {
        if (e.Key != System.Windows.Input.Key.Escape) return;
        if (_pwMode) { CancelPassword(); e.Handled = true; }
        else CloseForms();
    }

    private void PasswordBox_KeyDown(object sender, System.Windows.Input.KeyEventArgs e)
    {
        if (e.Key == System.Windows.Input.Key.Enter)
            OkButton_Click(null, null);
    }

    private async void OkButton_Click(object sender, RoutedEventArgs e)
    {
        var pass = PasswordBox.Password;
        if (string.IsNullOrEmpty(pass)) { PasswordError.Text = "Введите пароль"; return; }

        // 1) локальный аварийный пароль (работает без сервера)
        if (!string.IsNullOrEmpty(_cfg.LocalAdminPassword) && pass == _cfg.LocalAdminPassword)
        {
            EnterMaintenance();
            return;
        }

        // 2) проверка на сервере; верный пароль запоминаем (хешем), чтобы потом выйти и без связи
        var error = await _client.ExitAuthAsync(pass);
        if (error == null) { _ = Task.Run(() => ExitKeyCache.Remember(pass)); EnterMaintenance(); return; }
        if (error == OfflineError)
        {
            // 3) сервера нет — подходит пароль администратора, которым уже выходили на этом ПК
            if (await Task.Run(() => ExitKeyCache.Matches(pass))) { EnterMaintenance(); return; }
            PasswordError.Text = string.IsNullOrEmpty(_cfg.LocalAdminPassword)
                ? "Нет связи с сервером, а аварийный пароль в agent.json не задан"
                : "Нет связи с сервером. Подойдёт аварийный пароль из agent.json";
            return;
        }
        if (error == WrongPasswordError && await Task.Run(() => ExitKeyCache.Matches(pass))) ExitKeyCache.Forget(); // пароль сменили в панели
        PasswordError.Text = error;
    }

    /// <summary>Выход в обычный Windows. Обратно: Ctrl+Shift+F12 или «Вернуть киоск» в админке.</summary>
    private void EnterMaintenance()
    {
        _pwMode = false;
        _maintenance = true;
        PasswordBox.Clear();
        Topmost = false;
        _screen = Screen.None;    // при возврате экран перерисуется
        Hide();
        try { Process.Start(new ProcessStartInfo("explorer.exe") { UseShellExecute = true }); } catch { }
    }

    private void LeaveMaintenance()
    {
        if (!_maintenance) return;
        _maintenance = false;
        _screen = Screen.None;
        // рабочий стол закрываем, только если он открыт поверх киоска, а не штатная оболочка
        if (_kiosk)
            foreach (var p in Process.GetProcessesByName("explorer"))
                try { p.Kill(); } catch { }
        MouseSettings.Remember(force: true); // администратор мог настроить мышь в Windows — это новый образец
        Show();
        Activate();
        RefreshScreen();
    }

    private static bool IsShellReplaced()
    {
        try
        {
            var shell = Microsoft.Win32.Registry.GetValue(@"HKEY_CURRENT_USER\Software\Microsoft\Windows NT\CurrentVersion\Winlogon", "Shell", null) as string;
            return shell != null && shell.Contains("ClubShell", StringComparison.OrdinalIgnoreCase);
        }
        catch { return false; }
    }

    private async void GameButton_Click(object sender, RoutedEventArgs e)
    {
        if (_launching) return;
        if (sender is System.Windows.Controls.Button b && b.Tag is GameTileViewModel vm)
            await LaunchGameAsync(vm.Game);
    }

    private int _bringWatch; // номер текущего слежения за окном запущенной игры

    /// <summary>
    /// Игру часто запускает посредник (Steam, Epic, лаунчер самой игры), и Windows не даёт её окну выйти вперёд:
    /// окно открывается позади лаунчера, пока не нажмёшь Alt+Tab. Поэтому 90 секунд следим за новыми окнами
    /// и выводим их, но только пока впереди сам лаунчер: игру, которая уже на экране, и окно, выбранное гостем, не трогаем.
    /// Каждое новое окно выводим не больше одного раза; зависшее (игра грузится) — когда снова начнёт отвечать.
    /// </summary>
    private async void BringNewWindowsToFront(HashSet<IntPtr> before)
    {
        var id = ++_bringWatch;
        var seen = new HashSet<IntPtr>(before);
        var pending = new List<IntPtr>(); // новые окна, которые ещё не выводили
        var sw = Stopwatch.StartNew();
        while (sw.Elapsed < TimeSpan.FromSeconds(90) && id == _bringWatch)
        {
            await Task.Delay(400);
            if (id != _bringWatch) return;
            try
            {
                var mine = new WindowInteropHelper(this).Handle;
                var front = GetForegroundWindow();
                foreach (var w in EnumerateWindows(icons: false))
                    if (seen.Add(w.Hwnd))
                    {
                        // ждём, если впереди лаунчер или то, что открылось после запуска (окошко Steam «Запуск…»);
                        // впереди окно, которое гость открыл раньше сам, — не ждём
                        if (front == mine || front == IntPtr.Zero || !before.Contains(front)) pending.Add(w.Hwnd);
                    }
                pending.Remove(front); // уже впереди само — больше не трогаем, даже если гость потом вернётся в лаунчер
                pending.RemoveAll(h => !IsWindow(h) || !IsWindowVisible(h));
                if (pending.Count == 0 || !CanSwitch || _switcherVisible || _launching) continue;
                if (front != mine && front != IntPtr.Zero) continue;
                var target = pending.FirstOrDefault(h => !IsHungAppWindow(h)); // в зависшее окно не лезем: лаунчер подвиснет вместе с ним
                if (target == IntPtr.Zero) continue;
                pending.Remove(target);
                var title = new StringBuilder(256);
                GetWindowText(target, title, title.Capacity);
                Log.Write("игра: вывожу вперёд «" + title + "»");
                FocusWindow(target);
            }
            catch (Exception ex)
            {
                Log.Write("игра: окно не выведено: " + ex.Message);
                return;
            }
        }
    }

    private async Task LaunchGameAsync(GameConfig g)
    {
        _launching = true;
        var before = new HashSet<IntPtr>();
        try { foreach (var w in EnumerateWindows(icons: false)) before.Add(w.Hwnd); } catch { }
        // лаунчер сейчас впереди, поэтому может разрешить любому процессу (Steam, игре) забрать экран
        AllowSetForegroundWindow(-1); // ASFW_ANY
        LoadingText.Text = "Запускаем " + g.Name;
        LoadingOverlay.Visibility = Visibility.Visible;
        try
        {
            Process proc = null;
            var psi = new ProcessStartInfo
            {
                FileName = g.Command,
                UseShellExecute = true
            };
            if (!string.IsNullOrEmpty(g.Args)) psi.Arguments = g.Args;
            // многие игры ищут свои файлы в рабочем каталоге
            if (g.Command.EndsWith(".exe", StringComparison.OrdinalIgnoreCase) && File.Exists(g.Command)) psi.WorkingDirectory = Path.GetDirectoryName(g.Command);
            try { proc = Process.Start(psi); }
            catch (Exception ex)
            {
                Log.Write("запуск «" + g.Name + "»: " + ex.Message);
                ShowToast("Не удалось запустить: " + g.Name);
                return;
            }

            if (proc == null || g.Command.StartsWith("steam://", StringComparison.OrdinalIgnoreCase))
            {
                // steam:// или shell-команда — процесс игры отследить сложно, ждём фиксированно
                await Task.Delay(4000);
            }
            else
            {
                // прямой exe — ждём появления окна (или завершения/таймаута)
                var sw = Stopwatch.StartNew();
                while (sw.ElapsedMilliseconds < 15000)
                {
                    try
                    {
                        proc.Refresh();
                        if (proc.HasExited) break;
                        if (proc.MainWindowHandle != IntPtr.Zero) break;
                    }
                    catch { break; }
                    await Task.Delay(250);
                }
            }
        }
        catch { }
        finally
        {
            LoadingOverlay.Visibility = Visibility.Collapsed;
            _launching = false;
            BringNewWindowsToFront(before);
        }
    }

    private bool _mouseLoading;

    private void MouseBtn_Click(object sender, RoutedEventArgs e)
    {
        CloseForms();
        LoadMouse();
        MouseView.Visibility = Visibility.Visible;
    }

    /// <summary>Показать в окне «Мышь» то, что сейчас стоит в Windows.</summary>
    private void LoadMouse()
    {
        _mouseLoading = true;
        try
        {
            var s = MouseSettings.Read();
            MouseSpeedSlider.Value = Math.Clamp(s.Speed, MouseSettings.MinSpeed, MouseSettings.MaxSpeed);
            MouseWheelSlider.Value = Math.Clamp(s.Wheel, MouseSettings.MinWheel, MouseSettings.MaxWheel);
            MouseDoubleSlider.Value = Math.Clamp((int)s.DoubleClick, MouseSettings.MinDoubleClick, MouseSettings.MaxDoubleClick);
            ShowMouseToggle(MousePrecisionBtn, MouseSettings.Precision(s));
            ShowMouseToggle(MouseSwapBtn, s.Swapped);
        }
        catch (Exception ex) { Log.Write("мышь: не прочитано: " + ex.Message); }
        finally { _mouseLoading = false; }
        ShowMouseValues();
    }

    private void ShowMouseValues()
    {
        MouseSpeedText.Text = ((int)MouseSpeedSlider.Value).ToString();
        MouseWheelText.Text = ((int)MouseWheelSlider.Value).ToString();
        MouseDoubleText.Text = (int)MouseDoubleSlider.Value + " мс";
    }

    private static void ShowMouseToggle(Button b, bool on)
    {
        b.Tag = on;
        b.Content = on ? "Вкл" : "Выкл";
        b.Background = (Brush)Application.Current.Resources[on ? "Play" : "Raised"];
        b.Foreground = (Brush)Application.Current.Resources[on ? "Ink" : "Light"];
    }

    private void MouseSlider_ValueChanged(object sender, RoutedPropertyChangedEventArgs<double> e)
    {
        if (_mouseLoading || !IsLoaded) return; // при загрузке разметки ползунки тоже срабатывают
        ShowMouseValues();
        try
        {
            var v = (int)Math.Round(e.NewValue);
            if (sender == MouseSpeedSlider) MouseSettings.SetSpeed(v);
            else if (sender == MouseWheelSlider) MouseSettings.SetWheel(v);
            else if (sender == MouseDoubleSlider) MouseSettings.SetDoubleClick(v);
        }
        catch (Exception ex) { Log.Write("мышь: не изменено: " + ex.Message); }
    }

    private void MousePrecision_Click(object sender, RoutedEventArgs e)
    {
        var on = MousePrecisionBtn.Tag is not true;
        try { MouseSettings.SetPrecision(on); } catch (Exception ex) { Log.Write("мышь: точность: " + ex.Message); }
        ShowMouseToggle(MousePrecisionBtn, on);
    }

    private void MouseSwap_Click(object sender, RoutedEventArgs e)
    {
        var on = MouseSwapBtn.Tag is not true;
        try { MouseSettings.SetSwapped(on); } catch (Exception ex) { Log.Write("мышь: кнопки: " + ex.Message); }
        ShowMouseToggle(MouseSwapBtn, on);
    }

    private void MouseReset_Click(object sender, RoutedEventArgs e)
    {
        MouseSettings.Restore();
        LoadMouse();
    }

    private void MouseClose_Click(object sender, RoutedEventArgs e) => MouseView.Visibility = Visibility.Collapsed;

    private void MouseWindows_Click(object sender, RoutedEventArgs e)
    {
        MouseView.Visibility = Visibility.Collapsed;
        if (!MouseSettings.OpenDialog()) ShowToast("Настройки мыши не открылись");
    }

    private void NvidiaBtn_Click(object sender, RoutedEventArgs e)
    {
        // 1) явная команда из agent.json (если задана): cmd /c, а «shell:AppsFolder\…» — как приложение Магазина
        if (!string.IsNullOrEmpty(_cfg?.NvidiaCommand) && TryLaunchCommand(_cfg.NvidiaCommand))
            return;

        // 2) nvcplui.exe через App Paths / PATH
        if (TryLaunch("nvcplui.exe")) return;

        // 3) классический путь драйвера
        if (TryLaunch(Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.ProgramFiles),
            @"NVIDIA Corporation\Control Panel Client\nvcplui.exe"))) return;

        // 4) System32
        if (TryLaunch(Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.System),
            "nvcplui.exe"))) return;

        // 5) версия из Microsoft Store (DCH-драйверы): exe в WindowsApps напрямую не запускается,
        //    приложение активируется по AppUserModelID
        if (StoreApp.Launch("NVIDIACorp.NVIDIAControlPanel")) return;

        // Панель NVIDIA не найдена автоматически — используйте nvidia_command в agent.json
        Log.Write("NVIDIA: панель не найдена. Задайте nvidia_command в agent.json");
        ShowToast("Панель NVIDIA не найдена на этом компьютере");
    }

    // Запуск произвольной команды с аргументами (через cmd /c: start, пути с пробелами).
    private static bool TryLaunchCommand(string command)
    {
        // «shell:AppsFolder\…!App» — приложение из Магазина; cmd такое не понимает
        if (command.StartsWith("shell:", StringComparison.OrdinalIgnoreCase))
        {
            var id = command.Contains('\\') ? command[(command.LastIndexOf('\\') + 1)..] : "";
            return (id.Contains('!') && StoreApp.Activate(id)) || TryLaunch("explorer.exe", command);
        }
        try
        {
            var psi = new ProcessStartInfo("cmd.exe", "/c " + command)
            {
                UseShellExecute = false,
                CreateNoWindow = true
            };
            Process.Start(psi);
            return true;
        }
        catch { return false; }
    }

    private static bool TryLaunch(string file, string args = null)
    {
        try
        {
            var psi = new ProcessStartInfo(file) { UseShellExecute = true };
            if (args != null) psi.Arguments = args;
            if (Path.IsPathRooted(file) && !File.Exists(file)) return false;
            Process.Start(psi);
            return true;
        }
        catch
        {
            return false;
        }
    }

    // ===== Кастомный Alt+Tab =====

    private void InstallAltTabHook()
    {
        try
        {
            _hookProc = AltTabHookCallback;
            _hook = SetWindowsHookEx(WH_KEYBOARD_LL, _hookProc, IntPtr.Zero, 0);
        }
        catch { }
    }

    private void UninstallAltTabHook()
    {
        try
        {
            if (_hook != IntPtr.Zero) { UnhookWindowsHookEx(_hook); _hook = IntPtr.Zero; }
        }
        catch { }
    }

    private IntPtr AltTabHookCallback(int nCode, IntPtr wParam, IntPtr lParam)
    {
        if (nCode >= 0)
        {
            int vk = Marshal.ReadInt32(lParam);
            int msg = (int)wParam;
            bool down = msg == WM_KEYDOWN || msg == WM_SYSKEYDOWN;
            bool up = msg == WM_KEYUP || msg == WM_SYSKEYUP;

            // в киоске нет «Пуска»; на заблокированном ПК нельзя переключать окна
            if (!_maintenance)
            {
                var alt = (GetAsyncKeyState(VK_MENU) & 0x8000) != 0;
                var blocked = _screen != Screen.Launcher;
                if ((vk == VK_LWIN || vk == VK_RWIN) && (_kiosk || blocked)) return (IntPtr)1;
                if (blocked && alt && (vk == VK_TAB || vk == VK_ESCAPE)) return (IntPtr)1;
            }

            if (!_maintenance && vk == VK_TAB && down && (GetAsyncKeyState(VK_MENU) & 0x8000) != 0)
            {
                bool reverse = (GetAsyncKeyState(VK_LSHIFT) & 0x8000) != 0 || (GetAsyncKeyState(VK_RSHIFT) & 0x8000) != 0;
                Dispatcher.BeginInvoke(() => OnAltTab(reverse));
                return (IntPtr)1; // глотаем системный Alt+Tab
            }

            if (up && (vk == VK_MENU || vk == VK_LMENU || vk == VK_RMENU) && _switcherVisible)
            {
                Dispatcher.BeginInvoke(ActivateSelection);
            }
        }
        return CallNextHookEx(_hook, nCode, wParam, lParam);
    }

    // Вызовы из перехватчика приходят с задержкой: ПК мог заблокироваться между нажатием и показом.
    private bool CanSwitch => _screen == Screen.Launcher && !_maintenance && _clock.CanPlay(NowMs);

    private void OnAltTab(bool reverse)
    {
        if (!CanSwitch) return;
        if (!_switcherVisible) ShowSwitcher();
        else CycleSwitcher(reverse);
    }

    private void ShowSwitcher()
    {
        var wins = EnumerateWindows();
        if (wins.Count == 0) return;
        _windows = wins;
        _selIndex = 0;
        AltTabList.ItemsSource = wins.Select(w => new WinCardViewModel { Title = w.Title, Icon = w.Icon }).ToList();
        UpdateAltTabSelection();
        _switcherPrevTopmost = Topmost;
        Topmost = true;
        Activate();
        AltTabOverlay.Visibility = Visibility.Visible;
        _switcherVisible = true;
    }

    private void CycleSwitcher(bool reverse)
    {
        if (_windows == null || _windows.Count == 0) return;
        _selIndex += reverse ? -1 : 1;
        if (_selIndex < 0) _selIndex = _windows.Count - 1;
        if (_selIndex >= _windows.Count) _selIndex = 0;
        UpdateAltTabSelection();
    }

    private void UpdateAltTabSelection()
    {
        if (AltTabList.ItemsSource is List<WinCardViewModel> cards)
            for (int i = 0; i < cards.Count; i++)
                cards[i].Selected = i == _selIndex;
    }

    private void ActivateSelection()
    {
        if (!_switcherVisible) return;
        var hwnd = (_windows != null && _selIndex >= 0 && _selIndex < _windows.Count) ? _windows[_selIndex].Hwnd : IntPtr.Zero;
        HideAltTab(); // сначала убираем лаунчер с topmost
        if (hwnd != IntPtr.Zero && CanSwitch)
            FocusWindow(hwnd); // затем поднимаем выбранное окно наверх
    }

    private static void FocusWindow(IntPtr hwnd)
    {
        try
        {
            if (hwnd == IntPtr.Zero) return;
            if (IsIconic(hwnd)) ShowWindow(hwnd, SW_RESTORE);
            ShowWindow(hwnd, SW_SHOW);
            // явно ставим окно на самый верх z-порядка (поверх лаунчера)
            SetWindowPos(hwnd, HWND_TOP, 0, 0, 0, 0, SWP_NOMOVE | SWP_NOSIZE);

            uint targetPid;
            uint targetThread = GetWindowThreadProcessId(hwnd, out targetPid);
            uint ourThread = GetCurrentThreadId();

            if (targetThread != ourThread)
            {
                AttachThreadInput(ourThread, targetThread, true);
                SetForegroundWindow(hwnd);
                AttachThreadInput(ourThread, targetThread, false);
            }
            else
            {
                SetForegroundWindow(hwnd);
            }
            SetForegroundWindow(hwnd);
        }
        catch { }
    }

    private void HideAltTab()
    {
        AltTabOverlay.Visibility = Visibility.Collapsed;
        Topmost = _switcherPrevTopmost;
        _switcherVisible = false;
        _windows = null;
    }

    private List<WinInfo> EnumerateWindows(bool icons = true)
    {
        var result = new List<WinInfo>();
        var myHwnd = new WindowInteropHelper(this).Handle;
        EnumWindows((hwnd, lParam) =>
        {
            if (hwnd == myHwnd) return true;
            if (!IsWindowVisible(hwnd)) return true;
            int exStyle = GetWindowLong(hwnd, GWL_EXSTYLE);
            if ((exStyle & WS_EX_TOOLWINDOW) != 0) return true;
            var sb = new StringBuilder(256);
            GetWindowText(hwnd, sb, sb.Capacity);
            var title = sb.ToString().Trim();
            if (title.Length == 0) return true;
            if (title == "Program Manager" || title == "Vexel") return true;
            if (!icons)
            {
                GetWindowThreadProcessId(hwnd, out uint pid);
                if (pid == Environment.ProcessId) return true; // свои окна (уведомления и т. п.)
            }
            result.Add(new WinInfo { Hwnd = hwnd, Title = title, Icon = icons ? GetWindowIcon(hwnd) : null });
            return true;
        }, IntPtr.Zero);
        return result;
    }

    private static ImageSource GetWindowIcon(IntPtr hwnd)
    {
        try
        {
            IntPtr hIcon = SendMessage(hwnd, WM_GETICON, (IntPtr)1, IntPtr.Zero); // ICON_BIG
            if (hIcon == IntPtr.Zero) hIcon = SendMessage(hwnd, WM_GETICON, (IntPtr)2, IntPtr.Zero); // ICON_SMALL2
            if (hIcon == IntPtr.Zero) hIcon = GetClassLongPtr(hwnd, GCL_HICON);
            if (hIcon == IntPtr.Zero) hIcon = GetClassLongPtr(hwnd, GCL_HICONSM);
            if (hIcon != IntPtr.Zero)
                return Imaging.CreateBitmapSourceFromHIcon(hIcon, Int32Rect.Empty, BitmapSizeOptions.FromEmptyOptions());
        }
        catch { }
        return null;
    }

    private class WinInfo
    {
        public IntPtr Hwnd;
        public string Title;
        public ImageSource Icon;
    }

    private void ExecuteCommand(string kind)
    {
        switch (kind)
        {
            case "close_apps": CloseApps(); break;
            case "shutdown": RunShutdown("/s"); break;
            case "reboot": RunShutdown("/r"); break;
            case "exit_to_admin": EnterMaintenance(); break;
            case "return_to_kiosk": LeaveMaintenance(); break;
        }
    }

    // Сообщение администратора — уведомление поверх игры. Мышь и клавиатура остаются у игры,
    // поэтому закрывать его не нужно: оно исчезает само (раньше окно с кнопкой «Понятно» вставало поверх игры,
    // а нажать кнопку было нельзя — мышь держала игра).
    private static void ShowMessage(string text)
    {
        Toast.Message(text);
        try { System.Media.SystemSounds.Exclamation.Play(); } catch { }
    }

    private static void RunShutdown(string flag)
    {
        try
        {
            Process.Start(new ProcessStartInfo("shutdown.exe", $"{flag} /t 0 /f")
            {
                UseShellExecute = false,
                CreateNoWindow = true
            });
        }
        catch { }
    }

    private static readonly HashSet<string> ProtectedProcesses = new(StringComparer.OrdinalIgnoreCase)
    {
        "explorer", "dwm", "csrss", "wininit", "winlogon", "services", "lsass", "svchost",
        "smss", "fontdrvhost", "sihost", "taskhostw", "ctfmon", "runtimebroker",
        "shellexperiencehost", "startmenuexperiencehost", "textinputhost", "applicationframehost",
        "clubshell", "clubagent.service", "faceit", "esportal"
    };

    /// <param name="since">null — закрыть всё; иначе только окна и то, что запустили после этого момента,
    /// чтобы не трогать фоновые программы из автозапуска.</param>
    private static void CloseApps(DateTime? since = null)
    {
        var mySession = Process.GetCurrentProcess().SessionId;
        foreach (var p in Process.GetProcesses())
        {
            try
            {
                if (p.Id == Process.GetCurrentProcess().Id) continue;
                if (p.SessionId != mySession) continue;
                if (ProtectedProcesses.Contains(p.ProcessName)) continue;
                if (since != null && p.MainWindowHandle == IntPtr.Zero && p.StartTime < since) continue;
                p.Kill();
            }
            catch { }
        }
    }
}

public class GameTileViewModel : System.ComponentModel.INotifyPropertyChanged
{
    public Club.Core.GameConfig Game { get; set; }
    public string Name => Game.Name;
    public ImageSource Icon { get; set; }

    private ImageSource _cover;
    public ImageSource Cover
    {
        get => _cover;
        set
        {
            _cover = value;
            PropertyChanged?.Invoke(this, new System.ComponentModel.PropertyChangedEventArgs(nameof(Cover)));
        }
    }

    public event System.ComponentModel.PropertyChangedEventHandler PropertyChanged;
}

public class ProductVm : System.ComponentModel.INotifyPropertyChanged
{
    public long Id { get; set; }
    public string Name { get; set; } = "";
    public string Ask { get; set; } = "";

    private string _price = "";
    public string PriceLabel { get => _armed ? Ask + _price : _price; set => _price = value; }

    private bool _armed;
    public bool Armed
    {
        get => _armed;
        set
        {
            _armed = value;
            PropertyChanged?.Invoke(this, new System.ComponentModel.PropertyChangedEventArgs(null));
        }
    }

    public event System.ComponentModel.PropertyChangedEventHandler PropertyChanged;
}

public class OfferVm : ProductVm
{
    public long TariffId { get; set; }
    public long Minutes { get; set; }
}

public class CategoryVm
{
    public string Name { get; set; } = "";
    public string PriceLabel { get; set; } = "";
}

public class WinCardViewModel : System.ComponentModel.INotifyPropertyChanged
{
    public string Title { get; set; }
    public ImageSource Icon { get; set; }

    private bool _selected;
    public bool Selected
    {
        get => _selected;
        set
        {
            _selected = value;
            PropertyChanged?.Invoke(this, new System.ComponentModel.PropertyChangedEventArgs(nameof(Selected)));
        }
    }

    public event System.ComponentModel.PropertyChangedEventHandler PropertyChanged;
}
