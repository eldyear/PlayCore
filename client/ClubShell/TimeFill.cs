using System;
using System.Windows;
using System.Windows.Media;

namespace Club.Shell;

/// <summary>Заливка плашки: площадь равна доле оставшегося времени, граница идёт под 45°, как в логотипе и на карте зала.</summary>
public class TimeFill : FrameworkElement
{
    public static readonly DependencyProperty ShareProperty = DependencyProperty.Register(nameof(Share), typeof(double), typeof(TimeFill),
        new FrameworkPropertyMetadata(1.0, FrameworkPropertyMetadataOptions.AffectsRender));
    public static readonly DependencyProperty FillProperty = DependencyProperty.Register(nameof(Fill), typeof(Brush), typeof(TimeFill),
        new FrameworkPropertyMetadata(Brushes.Teal, FrameworkPropertyMetadataOptions.AffectsRender));

    public double Share { get => (double)GetValue(ShareProperty); set => SetValue(ShareProperty, value); }
    public Brush Fill { get => (Brush)GetValue(FillProperty); set => SetValue(FillProperty, value); }

    protected override void OnRender(DrawingContext dc)
    {
        double w = ActualWidth, h = ActualHeight, area = Math.Clamp(Share, 0, 1) * w * h;
        if (area <= 0) return;
        // граница — прямая x + y = c; подбираем c, чтобы площадь под ней совпала с нужной
        double s = Math.Min(w, h), l = Math.Max(w, h), c;
        if (area <= s * s / 2) c = Math.Sqrt(2 * area);
        else if (area <= s * l - s * s / 2) c = area / s + s / 2;
        else c = w + h - Math.Sqrt(2 * (w * h - area));

        var g = new StreamGeometry();
        using (var ctx = g.Open())
        {
            ctx.BeginFigure(new Point(0, 0), true, true);
            ctx.LineTo(new Point(Math.Min(c, w), 0), false, false);
            if (c > w) ctx.LineTo(new Point(w, c - w), false, false);
            if (c > h) ctx.LineTo(new Point(c - h, h), false, false);
            ctx.LineTo(new Point(0, Math.Min(c, h)), false, false);
        }
        dc.DrawGeometry(Fill, null, g);
    }
}
