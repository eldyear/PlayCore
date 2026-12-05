using System;
using System.Windows;
using System.Windows.Media;
using System.Windows.Threading;

namespace Club.Shell;

/// <summary>
/// Заливка плашки: площадь равна доле оставшегося времени, граница идёт под 45°, как в логотипе и на карте зала.
/// У кромки — отколовшиеся пиксели (как квадрат в логотипе); с Animate они медленно уходят прочь шагами.
/// </summary>
public class TimeFill : FrameworkElement
{
    public static readonly DependencyProperty ShareProperty = DependencyProperty.Register(nameof(Share), typeof(double), typeof(TimeFill),
        new FrameworkPropertyMetadata(1.0, (d, e) => ((TimeFill)d).StepTo((double)e.OldValue)));
    public static readonly DependencyProperty FillProperty = DependencyProperty.Register(nameof(Fill), typeof(Brush), typeof(TimeFill),
        new FrameworkPropertyMetadata(Brushes.Teal, FrameworkPropertyMetadataOptions.AffectsRender));
    public static readonly DependencyProperty HoleProperty = DependencyProperty.Register(nameof(Hole), typeof(Brush), typeof(TimeFill),
        new FrameworkPropertyMetadata(null, FrameworkPropertyMetadataOptions.AffectsRender));
    public static readonly DependencyProperty PixelProperty = DependencyProperty.Register(nameof(Pixel), typeof(double), typeof(TimeFill),
        new FrameworkPropertyMetadata(0.0, FrameworkPropertyMetadataOptions.AffectsRender));
    public static readonly DependencyProperty AnimateProperty = DependencyProperty.Register(nameof(Animate), typeof(bool), typeof(TimeFill),
        new FrameworkPropertyMetadata(false, (d, e) => ((TimeFill)d).UpdateTimer()));

    public double Share { get => (double)GetValue(ShareProperty); set => SetValue(ShareProperty, value); }
    public Brush Fill { get => (Brush)GetValue(FillProperty); set => SetValue(FillProperty, value); }
    /// <summary>Цвет «выбитых» пикселей внутри заливки (цвет фона под ней). Нет — без них.</summary>
    public Brush Hole { get => (Brush)GetValue(HoleProperty); set => SetValue(HoleProperty, value); }
    /// <summary>Размер пикселя у кромки; 0 — ровная кромка.</summary>
    public double Pixel { get => (double)GetValue(PixelProperty); set => SetValue(PixelProperty, value); }
    public bool Animate { get => (bool)GetValue(AnimateProperty); set => SetValue(AnimateProperty, value); }

    private DispatcherTimer _timer, _stepper;
    private int _phase, _step;
    private double _from, _shown = double.NaN;

    /// <summary>Заливка доходит до новой доли рывками, по 7 шагов (как на карте зала в панели).</summary>
    private void StepTo(double old) => StepFrom(double.IsNaN(_shown) ? old : _shown);

    /// <summary>Вырасти из угла заново (при показе экрана).</summary>
    public void Grow() => StepFrom(0);

    private void StepFrom(double start)
    {
        if (!IsLoaded || !SystemParameters.ClientAreaAnimation) { _shown = double.NaN; InvalidateVisual(); return; }
        _from = start;
        _step = 0;
        if (_stepper == null)
        {
            _stepper = new DispatcherTimer { Interval = TimeSpan.FromMilliseconds(90) };
            _stepper.Tick += (s, e) =>
            {
                _step++;
                _shown = _step >= 7 ? double.NaN : _from + (Share - _from) * _step / 7;
                if (_step >= 7) _stepper.Stop();
                InvalidateVisual();
            };
        }
        _shown = _from;
        _stepper.Start();
    }

    public TimeFill() => IsVisibleChanged += (s, e) => UpdateTimer();

    private void UpdateTimer()
    {
        var run = Animate && IsVisible;
        if (run && _timer == null)
        {
            _timer = new DispatcherTimer { Interval = TimeSpan.FromMilliseconds(320) };
            _timer.Tick += (s, e) => { _phase++; InvalidateVisual(); };
            _timer.Start();
        }
        else if (!run && _timer != null) { _timer.Stop(); _timer = null; }
    }

    protected override void OnRender(DrawingContext dc)
    {
        double w = ActualWidth, h = ActualHeight, area = Math.Clamp(double.IsNaN(_shown) ? Share : _shown, 0, 1) * w * h;
        if (area <= 0 || w <= 0 || h <= 0) return;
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

        var p = Pixel;
        if (p <= 0 || c >= w + h) return;
        dc.PushClip(new RectangleGeometry(new Rect(0, 0, w, h)));
        // идём вдоль кромки сверху вниз; разброс фиксирован хешем, чтобы узор не прыгал
        double t0 = Math.Max(0, c - w), t1 = Math.Min(c, h), gap = 1.6 * p;
        for (int k = (int)(t0 / gap); k * gap <= t1; k++)
        {
            uint r = (uint)k * 2654435761u;
            double t = k * gap + (r % 7) / 7.0 * p;
            int o = (int)((r >> 8) % 9) - 2; // -2…6 клеток от кромки
            if (o == 0) continue;
            double x = c - t, y = t;
            if (o > 0)
            {
                // отколовшийся пиксель; при анимации отходит на клетку за шаг и тает, потом рождается у кромки снова
                int step = Animate ? (_phase + k * 5) % 6 : 0;
                dc.PushOpacity(1 - step / 6.0);
                Square(dc, Fill, x + (o + step) * p, y + (o + step) * p, p);
                dc.Pop();
                // у дальних — мелкая «пыль» по диагонали
                if (o > 3 && Animate) { var q = p / 2; Square(dc, Fill, x + (o + step + 3) * p, y + (o + step + 1) * p, q); }
            }
            else if (Hole != null && (!Animate || (_phase + k) % 9 != 0)) Square(dc, Hole, x + o * p, y + o * p, p);
        }
        dc.Pop();
    }

    private static void Square(DrawingContext dc, Brush b, double x, double y, double p) =>
        dc.DrawRectangle(b, null, new Rect(Math.Floor(x / p) * p, Math.Floor(y / p) * p, p, p));
}
