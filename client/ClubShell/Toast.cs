using System;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Interop;
using System.Windows.Media;
using System.Windows.Threading;
using System.Runtime.InteropServices;

namespace Club.Shell;

/// <summary>Уведомление в углу поверх игры. Не забирает фокус и не ловит мышь.</summary>
public static class Toast
{
    [DllImport("user32.dll")] private static extern int GetWindowLong(IntPtr h, int i);
    [DllImport("user32.dll")] private static extern int SetWindowLong(IntPtr h, int i, int v);

    private static Window _window;
    private static TextBlock _text;
    private static DispatcherTimer _timer;

    public static void Show(string message, int seconds = 4)
    {
        if (_window == null) Create();
        _text.Text = message;
        _window.Show();
        _window.UpdateLayout();
        _window.Left = SystemParameters.PrimaryScreenWidth - _window.ActualWidth - 16;
        _window.Top = 16;
        _window.Topmost = false;
        _window.Topmost = true; // снова поверх игры
        Motion.Slide((UIElement)_window.Content, 48, 0, ms: 420); // въезжает справа, как уведомления в Omarchy
        _timer.Stop();
        _timer.Interval = TimeSpan.FromSeconds(seconds);
        _timer.Start();
    }

    private static void Create()
    {
        static Brush Res(string key) => (Brush)Application.Current.FindResource(key);
        _text = new TextBlock { FontSize = 18, FontWeight = FontWeights.Bold, Foreground = Res("Ink"), TextWrapping = TextWrapping.Wrap, MaxWidth = 420 };
        _window = new Window
        {
            WindowStyle = WindowStyle.None, AllowsTransparency = true, Background = Brushes.Transparent,
            FontFamily = (FontFamily)Application.Current.FindResource("TextFont"),
            ShowInTaskbar = false, ShowActivated = false, Topmost = true, SizeToContent = SizeToContent.WidthAndHeight,
            Content = new Border
            {
                Padding = new Thickness(20, 14, 20, 14), Background = Res("Plate"), Child = _text,
                BorderBrush = Res("Play"), BorderThickness = new Thickness(6, 0, 0, 0)
            }
        };
        _window.SourceInitialized += (s, e) =>
        {
            var h = new WindowInteropHelper(_window).Handle;
            SetWindowLong(h, -20, GetWindowLong(h, -20) | 0x08000000 | 0x80 | 0x20); // NOACTIVATE | TOOLWINDOW | TRANSPARENT
        };
        _timer = new DispatcherTimer();
        _timer.Tick += (s, e) => { _timer.Stop(); _window.Hide(); };
    }
}
