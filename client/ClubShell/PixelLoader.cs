using System;
using System.Windows;
using System.Windows.Media;
using System.Windows.Threading;

namespace Club.Shell;

/// <summary>
/// Индикатор загрузки в стиле заливки временем: квадрат из пикселей заполняется по диагонали из угла (как плашки
/// времени), по кромке идёт яркая «комета», затем квадрат так же опустошается — и по кругу.
/// Всего Cells×Cells клеток и ~14 кадров/с — дёшево даже без видеокарты.
/// </summary>
public class PixelLoader : FrameworkElement
{
    public Brush Fill { get; set; } = Brushes.Teal;
    public int Cells { get; set; } = 7;
    public double Pixel { get; set; } = 14;
    /// <summary>Устарело (была длина строки квадратов).</summary>
    public int Count { get; set; }

    private readonly DispatcherTimer _timer = new() { Interval = TimeSpan.FromMilliseconds(70) };
    private int _phase;
    private Brush _light;

    private double Gap => Math.Max(2, Math.Round(Pixel / 6));

    public PixelLoader()
    {
        _timer.Tick += (s, e) => { _phase++; InvalidateVisual(); };
        IsVisibleChanged += (s, e) => { if (IsVisible) { _phase = 0; _timer.Start(); } else _timer.Stop(); };
    }

    protected override Size MeasureOverride(Size available)
    {
        var side = Cells * (Pixel + Gap) - Gap;
        return new Size(side, side);
    }

    protected override void OnRender(DrawingContext dc)
    {
        int n = Cells, diag = 2 * n - 1;           // диагоналей x + y = 0 … 2n-2
        int cycle = 2 * (diag + 2);                // заполнение, пауза, опустошение, пауза
        int t = _phase % cycle;
        bool filling = t < diag + 2;
        int front = filling ? t : t - (diag + 2);  // сколько диагоналей уже прошла кромка
        double step = Pixel + Gap;
        _light ??= Lighten(Fill);

        for (var y = 0; y < n; y++)
            for (var x = 0; x < n; x++)
            {
                int d = x + y;
                bool on = filling ? d < front : d >= front;
                double a = on ? 0.5 : 0.1;          // залитые — полупрозрачные, как сетка на плашках
                Brush b = Fill;
                if (d == front - 1) { b = _light; a = 1; }            // голова на кромке
                else if (d == front - 2) { b = _light; a = 0.45; }    // хвост
                dc.PushOpacity(a);
                dc.DrawRectangle(b, null, new Rect(x * step, y * step, Pixel, Pixel));
                dc.Pop();
            }
    }

    private static Brush Lighten(Brush b)
    {
        if (b is not SolidColorBrush s) return b;
        var c = s.Color;
        byte M(byte v) => (byte)(v + (255 - v) * 0.5);
        var l = new SolidColorBrush(Color.FromRgb(M(c.R), M(c.G), M(c.B)));
        l.Freeze();
        return l;
    }
}
