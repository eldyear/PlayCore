using System;
using System.Windows;
using System.Windows.Media;
using System.Windows.Media.Animation;

namespace Club.Shell;

/// <summary>
/// Появление элементов в духе Omarchy/Hyprland: «popin 87%» по кривой easeOutQuint (0.23, 1, 0.32, 1) и проявление.
/// Анимируются только масштаб и прозрачность, один раз при показе: это дёшево и не держит процессор.
/// В XAML: local:Motion.Pop="0.87" (масштаб, с которого начинается) и при желании local:Motion.Delay="80".
/// </summary>
public static class Motion
{
    private static readonly KeySpline Quint = new(0.23, 1, 0.32, 1);
    private static readonly KeySpline AlmostLinear = new(0.5, 0.5, 0.75, 1);

    public static readonly DependencyProperty PopProperty = DependencyProperty.RegisterAttached(
        "Pop", typeof(double), typeof(Motion), new PropertyMetadata(0.0, OnPopChanged));
    public static readonly DependencyProperty DelayProperty = DependencyProperty.RegisterAttached(
        "Delay", typeof(int), typeof(Motion), new PropertyMetadata(0));

    public static double GetPop(DependencyObject d) => (double)d.GetValue(PopProperty);
    public static void SetPop(DependencyObject d, double v) => d.SetValue(PopProperty, v);
    public static int GetDelay(DependencyObject d) => (int)d.GetValue(DelayProperty);
    public static void SetDelay(DependencyObject d, int v) => d.SetValue(DelayProperty, v);

    private static void OnPopChanged(DependencyObject d, DependencyPropertyChangedEventArgs e)
    {
        if (d is not UIElement el || (double)e.OldValue > 0) return;
        el.IsVisibleChanged += (s, a) =>
        {
            if ((bool)a.NewValue) Pop(el, GetPop(el), GetDelay(el));
        };
    }

    /// <summary>Выключены ли анимации в Windows (параметры быстродействия / специальные возможности).</summary>
    private static bool Enabled => SystemParameters.ClientAreaAnimation;

    /// <summary>Элемент вырастает из <paramref name="from"/> до полного размера и проявляется.</summary>
    public static void Pop(UIElement el, double from = 0.87, int delay = 0, int ms = 420)
    {
        if (el == null || !Enabled) return;
        el.RenderTransformOrigin = new Point(0.5, 0.5);
        var st = new ScaleTransform();
        el.RenderTransform = st;
        if (from < 1)
        {
            st.BeginAnimation(ScaleTransform.ScaleXProperty, Curve(from, delay, ms, Quint));
            st.BeginAnimation(ScaleTransform.ScaleYProperty, Curve(from, delay, ms, Quint));
        }
        el.BeginAnimation(UIElement.OpacityProperty, Curve(0, delay, ms * 2 / 3, AlmostLinear));
    }

    /// <summary>Элемент въезжает со сдвигом (dx, dy) и проявляется.</summary>
    public static void Slide(UIElement el, double dx, double dy, int delay = 0, int ms = 480)
    {
        if (el == null || !Enabled) return;
        var tt = new TranslateTransform();
        el.RenderTransform = tt;
        if (dx != 0) tt.BeginAnimation(TranslateTransform.XProperty, Curve(dx, delay, ms, Quint, 0));
        if (dy != 0) tt.BeginAnimation(TranslateTransform.YProperty, Curve(dy, delay, ms, Quint, 0));
        el.BeginAnimation(UIElement.OpacityProperty, Curve(0, delay, ms * 2 / 3, AlmostLinear));
    }

    /// <summary>
    /// От <paramref name="from"/> к <paramref name="to"/>. Задержка зашита в ключевые кадры, чтобы до старта элемент
    /// уже стоял в начальном положении; по окончании анимация снимается и остаётся обычное значение (to).
    /// </summary>
    private static AnimationTimeline Curve(double from, int delay, int ms, KeySpline spline, double to = 1) => new DoubleAnimationUsingKeyFrames
    {
        FillBehavior = FillBehavior.Stop,
        KeyFrames =
        {
            new DiscreteDoubleKeyFrame(from, KeyTime.FromTimeSpan(TimeSpan.Zero)),
            new DiscreteDoubleKeyFrame(from, KeyTime.FromTimeSpan(TimeSpan.FromMilliseconds(delay))),
            new SplineDoubleKeyFrame(to, KeyTime.FromTimeSpan(TimeSpan.FromMilliseconds(delay + ms)), spline),
        },
    };
}
