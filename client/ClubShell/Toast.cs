using System;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Interop;
using System.Windows.Media;
using System.Windows.Threading;
using System.Runtime.InteropServices;

namespace Club.Shell;

/// <summary>
/// Уведомления поверх игры. Не забирают фокус и не ловят мышь: игра продолжает получать клавиши и клики,
/// а уведомление исчезает само. Короткие — в правом углу, сообщения администратора — крупнее, сверху по центру.
/// </summary>
public static class Toast
{
    [DllImport("user32.dll")] private static extern int GetWindowLong(IntPtr h, int i);
    [DllImport("user32.dll")] private static extern int SetWindowLong(IntPtr h, int i, int v);
    [DllImport("user32.dll")] private static extern bool SetWindowPos(IntPtr h, IntPtr after, int x, int y, int cx, int cy, uint flags);

    private static Popup _small, _message;

    public static void Show(string message, int seconds = 4)
    {
        _small ??= new Popup(18, 420, null);
        _small.Show(message, seconds, center: false);
    }

    /// <summary>Сообщение администратора. Висит дольше, если текст длинный.</summary>
    public static void Message(string text)
    {
        _message ??= new Popup(24, 640, "Администратор пишет");
        _message.Show(text, Math.Clamp(8 + text.Length / 12, 10, 40), center: true);
    }

    /// <summary>Поднять видимые уведомления над окном, которое только что встало поверх всех (экран блокировки).</summary>
    public static void Raise()
    {
        _small?.Raise();
        _message?.Raise();
    }

    private sealed class Popup
    {
        private readonly Window _window;
        private readonly TextBlock _text;
        private readonly DispatcherTimer _timer = new();

        public Popup(double fontSize, double maxWidth, string title)
        {
            static Brush Res(string key) => (Brush)Application.Current.FindResource(key);
            _text = new TextBlock { FontSize = fontSize, FontWeight = FontWeights.Bold, Foreground = Res("Ink"), TextWrapping = TextWrapping.Wrap, MaxWidth = maxWidth };
            var body = new StackPanel();
            if (title != null) body.Children.Add(new TextBlock { Text = title, FontSize = 15, Foreground = Res("InkDim"), Margin = new Thickness(0, 0, 0, 6) });
            body.Children.Add(_text);
            _window = new Window
            {
                WindowStyle = WindowStyle.None, AllowsTransparency = true, Background = Brushes.Transparent,
                FontFamily = (FontFamily)Application.Current.FindResource("TextFont"),
                ShowInTaskbar = false, ShowActivated = false, Topmost = true, SizeToContent = SizeToContent.WidthAndHeight,
                Content = new Border
                {
                    Padding = title != null ? new Thickness(28, 20, 28, 22) : new Thickness(20, 14, 20, 14), Background = Res("Plate"), Child = body,
                    BorderBrush = Res("Play"), BorderThickness = new Thickness(6, 0, 0, 0)
                }
            };
            _window.SourceInitialized += (s, e) =>
            {
                var h = new WindowInteropHelper(_window).Handle;
                SetWindowLong(h, -20, GetWindowLong(h, -20) | 0x08000000 | 0x80 | 0x20); // NOACTIVATE | TOOLWINDOW | TRANSPARENT
            };
            _timer.Tick += (s, e) => { _timer.Stop(); _window.Hide(); };
        }

        public void Show(string message, int seconds, bool center)
        {
            _text.Text = message;
            _window.Show();
            _window.UpdateLayout();
            _window.Left = center ? (SystemParameters.PrimaryScreenWidth - _window.ActualWidth) / 2 : SystemParameters.PrimaryScreenWidth - _window.ActualWidth - 16;
            _window.Top = center ? 40 : 16;
            _window.Topmost = false;
            _window.Topmost = true; // снова поверх игры
            Motion.Slide((UIElement)_window.Content, center ? 0 : 48, center ? -32 : 0, ms: 420);
            _timer.Stop();
            _timer.Interval = TimeSpan.FromSeconds(seconds);
            _timer.Start();
        }

        public void Raise()
        {
            if (!_window.IsVisible) return;
            var h = new WindowInteropHelper(_window).Handle;
            SetWindowPos(h, new IntPtr(-1), 0, 0, 0, 0, 0x0001 | 0x0002 | 0x0010); // HWND_TOPMOST, NOSIZE | NOMOVE | NOACTIVATE
        }
    }
}
