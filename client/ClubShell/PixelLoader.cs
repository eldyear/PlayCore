using System;
using System.Windows;
using System.Windows.Media;
using System.Windows.Threading;

namespace Club.Shell;

/// <summary>Индикатор загрузки из пикселей: квадраты загораются по очереди, шагами.</summary>
public class PixelLoader : FrameworkElement
{
    public Brush Fill { get; set; } = Brushes.Teal;
    public int Count { get; set; } = 8;
    public double Pixel { get; set; } = 14;

    private readonly DispatcherTimer _timer = new() { Interval = TimeSpan.FromMilliseconds(110) };
    private int _phase;

    public PixelLoader()
    {
        _timer.Tick += (s, e) => { _phase++; InvalidateVisual(); };
        IsVisibleChanged += (s, e) => { if (IsVisible) { _phase = 0; _timer.Start(); } else _timer.Stop(); };
    }

    protected override Size MeasureOverride(Size available) => new(Count * Pixel * 1.5, Pixel);

    protected override void OnRender(DrawingContext dc)
    {
        var lit = _phase % (Count + 3);
        for (var i = 0; i < Count; i++)
        {
            dc.PushOpacity(i < lit ? 1 : 0.18);
            dc.DrawRectangle(Fill, null, new Rect(i * Pixel * 1.5, 0, Pixel, Pixel));
            dc.Pop();
        }
    }
}
