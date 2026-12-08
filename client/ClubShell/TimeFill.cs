using System;
using System.Diagnostics;
using System.Windows;
using System.Windows.Media;
using System.Windows.Threading;

namespace Club.Shell;

/// <summary>
/// Заливка плашки: площадь равна доле оставшегося времени, граница идёт под 45°, как в логотипе и на карте зала.
/// Заливка — полупрозрачная сетка пикселей, по кромке снизу вверх бежит комета (с Animate).
///
/// Бережём производительность клубного ПК:
/// - сетка и комета — два отдельных слоя; сетка рисуется только при изменении доли/размера/цвета,
///   кадр анимации перерисовывает лишь комету (несколько десятков клеток), а не весь экран;
/// - комета — 15 кадров/с и только пока окно лаунчера активно (во время игры не рисуется);
/// - без аппаратного ускорения (виртуалка, нет драйвера видеокарты) и при выключенных анимациях Windows —
///   никакой анимации, только статичная сетка.
/// </summary>
public class TimeFill : FrameworkElement
{
    public static readonly DependencyProperty ShareProperty = DependencyProperty.Register(nameof(Share), typeof(double), typeof(TimeFill),
        new FrameworkPropertyMetadata(1.0, (d, e) => ((TimeFill)d).StepTo((double)e.OldValue)));
    public static readonly DependencyProperty FillProperty = DependencyProperty.Register(nameof(Fill), typeof(Brush), typeof(TimeFill),
        new FrameworkPropertyMetadata(Brushes.Teal, FrameworkPropertyMetadataOptions.AffectsRender));
    public static readonly DependencyProperty HoleProperty = DependencyProperty.Register(nameof(Hole), typeof(Brush), typeof(TimeFill),
        new FrameworkPropertyMetadata(null));
    public static readonly DependencyProperty PixelProperty = DependencyProperty.Register(nameof(Pixel), typeof(double), typeof(TimeFill),
        new FrameworkPropertyMetadata(10.0, FrameworkPropertyMetadataOptions.AffectsRender));
    public static readonly DependencyProperty GridOpacityProperty = DependencyProperty.Register(nameof(GridOpacity), typeof(double), typeof(TimeFill),
        new FrameworkPropertyMetadata(0.45, (d, e) => ((TimeFill)d)._gridLayer.Opacity = (double)e.NewValue));
    public static readonly DependencyProperty AnimateProperty = DependencyProperty.Register(nameof(Animate), typeof(bool), typeof(TimeFill),
        new FrameworkPropertyMetadata(false, (d, e) => ((TimeFill)d).UpdateTimer()));
    public static readonly DependencyProperty SpeedProperty = DependencyProperty.Register(nameof(Speed), typeof(double), typeof(TimeFill),
        new FrameworkPropertyMetadata(0.5));

    public double Share { get => (double)GetValue(ShareProperty); set => SetValue(ShareProperty, value); }
    public Brush Fill { get => (Brush)GetValue(FillProperty); set => SetValue(FillProperty, value); }
    /// <summary>Устарело: раньше — «выбитые» пиксели; теперь между пикселями сетки и так виден фон.</summary>
    public Brush Hole { get => (Brush)GetValue(HoleProperty); set => SetValue(HoleProperty, value); }
    /// <summary>Размер пикселя сетки.</summary>
    public double Pixel { get => (double)GetValue(PixelProperty); set => SetValue(PixelProperty, value); }
    /// <summary>Непрозрачность пикселей сетки (голова кометы всегда яркая).</summary>
    public double GridOpacity { get => (double)GetValue(GridOpacityProperty); set => SetValue(GridOpacityProperty, value); }
    /// <summary>Бежит ли комета по кромке.</summary>
    public bool Animate { get => (bool)GetValue(AnimateProperty); set => SetValue(AnimateProperty, value); }
    /// <summary>Пробегов кометы в секунду (доля длины кромки).</summary>
    public double Speed { get => (double)GetValue(SpeedProperty); set => SetValue(SpeedProperty, value); }
    public static readonly DependencyProperty EveryProperty = DependencyProperty.Register(nameof(Every), typeof(double), typeof(TimeFill),
        new FrameworkPropertyMetadata(0.0));
    /// <summary>
    /// Раз в сколько секунд пролетает комета (0 — без перерыва). Между пролётами таймеров кадров нет вовсе —
    /// лаунчер не тратит процессор, пока кометы нет.
    /// </summary>
    public double Every { get => (double)GetValue(EveryProperty); set => SetValue(EveryProperty, value); }

    /// <summary>Шаг сетки (пиксель + зазор) — чтобы другие элементы можно было выровнять по клеткам.</summary>
    public double CellStep => Math.Max(3, Pixel) + CellGap;
    public double CellGap => Math.Max(2, Math.Round(Math.Max(3, Pixel) / 8));

    /// <summary>
    /// Облегчённый режим: WPF рисует без видеокарты (уровень 0 — программная отрисовка) или в Windows выключены анимации.
    /// </summary>
    public static bool Lite => (RenderCapability.Tier >> 16) == 0 || !SystemParameters.ClientAreaAnimation;

    private const double Tail = 0.35;
    private readonly DrawingVisual _gridLayer = new() { Opacity = 0.45 }, _cometLayer = new();
    private DispatcherTimer _timer, _stepper, _waker;
    private double _passStart;
    private readonly Stopwatch _clock = Stopwatch.StartNew();
    private readonly double _phase = new Random().NextDouble() * 3;
    private int _step;
    private double _from, _shown = double.NaN;
    private Window _window;

    // то, что нарисовано в слое сетки, — для кометы
    private string _gridKey = "";
    private int[] _edge = Array.Empty<int>(); // крайняя залитая клетка строки; -1 — строка пустая или залита целиком
    private double _p, _stepPx;
    private bool _cometDrawn;

    public TimeFill()
    {
        AddVisualChild(_gridLayer);
        AddVisualChild(_cometLayer);
        IsVisibleChanged += (s, e) => UpdateTimer();
        Loaded += (s, e) =>
        {
            if (_window != null) return;
            _window = Window.GetWindow(this);
            if (_window == null) return;
            _window.Activated += (_, _) => UpdateTimer();
            _window.Deactivated += (_, _) => UpdateTimer();
            UpdateTimer();
        };
    }

    protected override int VisualChildrenCount => 2;
    protected override Visual GetVisualChild(int index) => index == 0 ? _gridLayer : _cometLayer;

    /// <summary>Заливка доходит до новой доли рывками, по 7 шагов (как на карте зала в панели).</summary>
    private void StepTo(double old) => StepFrom(double.IsNaN(_shown) ? old : _shown);

    /// <summary>Вырасти из угла заново (при показе экрана).</summary>
    public void Grow() => StepFrom(0);

    private void StepFrom(double start)
    {
        if (!IsLoaded || Lite) { _shown = double.NaN; InvalidateVisual(); return; }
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

    private void UpdateTimer()
    {
        var run = Animate && IsVisible && !Lite && (_window?.IsActive ?? true);
        if (run && _timer == null && !(_waker?.IsEnabled ?? false)) StartPass();
        else if (!run)
        {
            _waker?.Stop();
            if (_timer != null) { _timer.Stop(); _timer = null; DrawComet(); }
        }
    }

    /// <summary>Один пролёт кометы снизу вверх; с Every — потом пауза до следующего.</summary>
    private void StartPass()
    {
        _passStart = _clock.Elapsed.TotalSeconds;
        _timer = new DispatcherTimer(DispatcherPriority.Render) { Interval = TimeSpan.FromMilliseconds(66) }; // ~15 кадров/с
        _timer.Tick += (s, e) =>
        {
            if (Every > 0 && (_clock.Elapsed.TotalSeconds - _passStart) * Speed > 1 + Tail) EndPass();
            else DrawComet();
        };
        _timer.Start();
    }

    private void EndPass()
    {
        _timer.Stop();
        _timer = null;
        DrawComet(); // убрать хвост
        if (_waker == null)
        {
            _waker = new DispatcherTimer();
            _waker.Tick += (s, e) => { _waker.Stop(); UpdateTimer(); };
        }
        var pass = (1 + Tail) / Math.Max(0.01, Speed);
        _waker.Interval = TimeSpan.FromSeconds(Math.Max(1, Every - pass));
        _waker.Start();
    }

    /// <summary>Кромка — прямая x + y = c; c подобрано так, чтобы площадь под ней была равна доле.</summary>
    private static double Edge(double w, double h, double share)
    {
        double area = Math.Clamp(share, 0, 1) * w * h, s = Math.Min(w, h), l = Math.Max(w, h);
        if (area <= s * s / 2) return Math.Sqrt(2 * area);
        if (area <= s * l - s * s / 2) return area / s + s / 2;
        return w + h - Math.Sqrt(2 * (w * h - area));
    }

    // вызывается при изменении размера, цвета, пикселя и на шагах роста; сам элемент ничего не рисует — только слои
    protected override void OnRender(DrawingContext dc)
    {
        DrawGrid();
        DrawComet();
    }

    private void DrawGrid()
    {
        double w = ActualWidth, h = ActualHeight;
        var share = double.IsNaN(_shown) ? Share : _shown;
        double p = Math.Max(3, Pixel), step = p + CellGap;
        int cols = (int)Math.Ceiling(w / step), rows = (int)Math.Max(0, Math.Ceiling(h / step));
        double c = share >= 0.999 ? double.MaxValue : share <= 0 || w <= 0 || h <= 0 ? 0 : Edge(w, h, share);

        var key = $"{w}|{h}|{p}|{(c == double.MaxValue ? -1 : Math.Round(c, 1))}|{Fill?.GetHashCode()}";
        if (key == _gridKey) return;
        _gridKey = key;
        _p = p;
        _stepPx = step;
        _edge = new int[rows];

        var g = new StreamGeometry();
        using (var ctx = g.Open())
            for (var y = 0; y < rows; y++)
            {
                var n = 0;
                for (var x = 0; x < cols && x * step + p / 2 + y * step + p / 2 < c; x++, n++)
                {
                    double x0 = x * step, y0 = y * step;
                    ctx.BeginFigure(new Point(x0, y0), true, true);
                    ctx.LineTo(new Point(x0 + p, y0), false, false);
                    ctx.LineTo(new Point(x0 + p, y0 + p), false, false);
                    ctx.LineTo(new Point(x0, y0 + p), false, false);
                }
                _edge[y] = n == 0 || n >= cols ? -1 : n - 1; // строка залита целиком — кромки в ней нет
            }
        g.Freeze();

        _gridLayer.Clip = new RectangleGeometry(new Rect(0, 0, w, h));
        _cometLayer.Clip = _gridLayer.Clip;
        using var dc = _gridLayer.RenderOpen();
        if (c > 0) dc.DrawGeometry(Fill, null, g);
    }

    /// <summary>Комета по кромке: яркая голова, затухающий хвост, слабое свечение за кромкой.</summary>
    private void DrawComet()
    {
        var rows = _edge.Length;
        if (_timer == null || rows == 0)
        {
            if (_cometDrawn) { using (_cometLayer.RenderOpen()) { } _cometDrawn = false; }
            return;
        }
        var head = Every > 0
            ? (_clock.Elapsed.TotalSeconds - _passStart) * Speed
            : (_clock.Elapsed.TotalSeconds + _phase) * Speed % (1 + Tail);
        // голова за краем, и хвоста уже не видно — слой пустой, лишний раз не перерисовываем
        if (head - Tail > 1 && !_cometDrawn) return;

        var light = Lighten(Fill);
        double dim = GridOpacity;
        var any = false;
        using (var dc = _cometLayer.RenderOpen())
            for (var y = 0; y < rows; y++)
            {
                double u = 1 - (double)y / Math.Max(1, rows - 1), k = head - u;
                if (k < 0 || k >= Tail || _edge[y] < 0) continue;
                var cm = Math.Pow(1 - k / Tail, 2);
                var ex = _edge[y];
                Cell(dc, light, ex, y, cm);                 // голова на кромке
                Cell(dc, light, ex - 1, y, cm * 0.3);       // свечение внутри
                Cell(dc, Fill, ex + 1, y, cm * dim * 0.6);  // свечение снаружи
                any = true;
            }
        _cometDrawn = any;
    }

    private void Cell(DrawingContext dc, Brush b, int x, int y, double alpha)
    {
        if (x < 0 || alpha < 0.02) return;
        dc.PushOpacity(Math.Min(1, alpha));
        dc.DrawRectangle(b, null, new Rect(x * _stepPx, y * _stepPx, _p, _p));
        dc.Pop();
    }

    private Brush _lightFor;
    private Brush _light;

    /// <summary>Голова кометы — цвет заливки, смешанный с белым.</summary>
    private Brush Lighten(Brush b)
    {
        if (ReferenceEquals(b, _lightFor) && _light != null) return _light;
        _lightFor = b;
        if (b is SolidColorBrush s)
        {
            var c = s.Color;
            byte M(byte v) => (byte)(v + (255 - v) * 0.5);
            var l = new SolidColorBrush(Color.FromRgb(M(c.R), M(c.G), M(c.B)));
            l.Freeze();
            _light = l;
        }
        else _light = b;
        return _light;
    }
}
