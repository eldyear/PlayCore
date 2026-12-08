package kg.vexel.tv;

import android.content.Context;
import android.graphics.Bitmap;
import android.graphics.Canvas;
import android.graphics.Color;
import android.graphics.Paint;
import android.view.View;

/**
 * Заливка как в панели и лаунчере: площадь = доля оставшегося времени, кромка под 45° (x + y = c),
 * сама заливка — сетка пикселей, по кромке снизу вверх бежит комета.
 * Сетка полупрозрачная (как в лаунчере ПК), надписи — непрозрачные клетки поверх.
 * Сетка рисуется один раз в картинку; кадры идут только во время пролёта кометы (~15 кадров/с),
 * между пролётами (every) вид не перерисовывается вовсе — телевизорам так легче.
 */
public class PixelFill extends View {
    private static final float TAIL = 0.35f;

    private float share = 0.6f, speed = 0.4f;
    private int color = Color.rgb(64, 200, 190), cell = 12;
    private boolean animate = true;
    private float gridAlpha = 1f;
    private long everyMs, passStart = android.os.SystemClock.uptimeMillis();
    private boolean waiting;
    private final Runnable nextPass = () -> { waiting = false; startPass(); };
    private final float phase = (float) (Math.random() * 3);
    private final Paint paint = new Paint();
    private Bitmap cache;
    private String cacheKey = "";
    // пиксельные надписи: строки текста, выложенные клетками той же сетки
    private String[] lines = new String[0];
    private float[] sizes = new float[0];
    private int textColor = Color.rgb(15, 42, 41), textLeft, textTop, textMaxWidth;

    public PixelFill(Context c) { super(c); }

    /** Непрозрачность клеток заливки (надписи и голова кометы всегда яркие). */
    public void setGridAlpha(float a) { gridAlpha = Math.max(0, Math.min(1, a)); cacheKey = ""; invalidate(); }

    /** Комета пролетает раз в seconds секунд (0 — без перерыва). */
    public void setEvery(float seconds) { everyMs = (long) (seconds * 1000); startPass(); }

    private void startPass() {
        removeCallbacks(nextPass);
        waiting = false;
        passStart = android.os.SystemClock.uptimeMillis();
        invalidate();
    }

    // показали заново (экран блокировки, плашка) — комета сразу, дальше по расписанию
    @Override
    protected void onVisibilityChanged(View changed, int visibility) {
        super.onVisibilityChanged(changed, visibility);
        if (visibility == VISIBLE && isShown()) startPass();
        else removeCallbacks(nextPass);
    }

    @Override
    protected void onDetachedFromWindow() {
        removeCallbacks(nextPass);
        super.onDetachedFromWindow();
    }

    public void set(float share, int color, boolean animate) {
        share = Math.max(0, Math.min(1, share));
        if (share == this.share && color == this.color && animate == this.animate) return;
        this.share = share;
        this.color = color;
        this.animate = animate;
        invalidate();
    }

    /** Размер задаёт родитель (экран или текст плашки): сама заливка места не просит. */
    @Override
    protected void onMeasure(int ws, int hs) {
        setMeasuredDimension(MeasureSpec.getMode(ws) == MeasureSpec.EXACTLY ? MeasureSpec.getSize(ws) : 0,
                MeasureSpec.getMode(hs) == MeasureSpec.EXACTLY ? MeasureSpec.getSize(hs) : 0);
    }

    /**
     * Надписи пиксельным шрифтом по клеткам той же сетки: внутри заливки — клетки цвета textColor,
     * за кромкой — клетки цвета заливки. scales — сколько клеток на точку шрифта для каждой строки;
     * строка переносится по словам в maxWidth, длинное слово уменьшает масштаб.
     */
    public void setText(String[] lines, int[] scales, int color, int left, int top, int maxWidth) {
        float[] f = new float[scales.length];
        for (int i = 0; i < f.length; i++) f[i] = scales[i];
        if (java.util.Arrays.equals(lines, this.lines) && java.util.Arrays.equals(f, this.sizes) && color == textColor
                && left == textLeft && top == textTop && maxWidth == textMaxWidth) return;
        this.lines = lines; this.sizes = f; textColor = color; textLeft = left; textTop = top; textMaxWidth = maxWidth;
        cacheKey = "";
        invalidate();
    }

    /**
     * Маска текста размером в клетки: true — клетка принадлежит букве. Каждая строка переносится по словам так,
     * чтобы целиком лечь в заливку на своей высоте (кромка диагональная: чем ниже, тем строка короче).
     */
    private boolean[][] textMask(int cols, int rows, int step, double c) {
        boolean[][] m = new boolean[rows][cols];
        int x0 = Math.round(textLeft / (float) step), y = Math.round(textTop / (float) step);
        int limit = textMaxWidth > 0 ? textMaxWidth / step : cols - x0;
        for (int i = 0; i < lines.length; i++) {
            String[] words = lines[i].trim().split("\\s+");
            for (int k = (int) sizes[i]; k >= 1; k--) {
                java.util.List<String> out = new java.util.ArrayList<>();
                int yy = y, w = 0;
                boolean ok = true;
                while (w < words.length) {
                    int room = Math.min(limit, room(c, yy + PixelFont.H * k, step) - x0 - 2) / k;
                    String line = words[w];
                    if (PixelFont.width(line) > room) { ok = false; break; }
                    while (w + 1 < words.length && PixelFont.width(line + " " + words[w + 1]) <= room) line += " " + words[++w];
                    w++;
                    out.add(line);
                    yy += PixelFont.H * k + 2 * k;
                }
                if (!ok && k > 1) continue; // слово не влезает — мельче
                for (String line : out) {
                    PixelFont.draw(m, line, x0, y, k);
                    y += PixelFont.H * k + 2 * k;
                }
                y += (int) sizes[i]; // отступ после блока
                break;
            }
        }
        return m;
    }

    /** Сколько клеток от левого края лежит внутри заливки на строке клеток row. */
    private static int room(double c, int row, int step) {
        if (c == Double.MAX_VALUE) return Integer.MAX_VALUE / 4;
        return (int) Math.floor((c - row * step) / step);
    }

    public void setCell(int px, float speed) { cell = Math.max(3, px); this.speed = speed; invalidate(); }

    /** Кромка: прямая x + y = c, площадь под ней равна доле. */
    private static double edge(double w, double h, double share) {
        double area = share * w * h, s = Math.min(w, h), l = Math.max(w, h);
        if (area <= s * s / 2) return Math.sqrt(2 * area);
        if (area <= s * l - s * s / 2) return area / s + s / 2;
        return w + h - Math.sqrt(2 * (w * h - area));
    }

    @Override
    protected void onDraw(Canvas canvas) {
        int w = getWidth(), h = getHeight();
        if (w <= 0 || h <= 0 || share <= 0) return;
        final int p = cell, gap = Math.max(2, Math.round(p / 8f)), step = p + gap;
        final int cols = (w + step - 1) / step, rows = (h + step - 1) / step;
        final double c = share >= 0.999f ? Double.MAX_VALUE : edge(w, h, share);

        String key = w + "|" + h + "|" + p + "|" + color + "|" + gridAlpha + "|" + (c == Double.MAX_VALUE ? -1 : Math.round(c)) + "|" + String.join("/", lines);
        if (!key.equals(cacheKey) || cache == null) {
            if (cache == null || cache.getWidth() != w || cache.getHeight() != h) {
                if (cache != null) cache.recycle();
                cache = Bitmap.createBitmap(w, h, Bitmap.Config.ARGB_8888);
            }
            cache.eraseColor(Color.TRANSPARENT);
            Canvas bc = new Canvas(cache);
            boolean[][] mask = textMask(cols, rows, step, c);
            for (int y = 0; y < rows; y++)
                for (int x = 0; x < cols; x++) {
                    boolean in = on(x, y, step, p, c), txt = mask[y][x];
                    if (!in && !txt) continue;
                    paint.setColor(txt ? (in ? textColor : color) : color); // буква «выбита» в заливке, за кромкой — наоборот
                    paint.setAlpha(txt ? 255 : Math.round(gridAlpha * 255));
                    bc.drawRect(x * step, y * step, x * step + p, y * step + p, paint);
                }
            cacheKey = key;
        }
        canvas.drawBitmap(cache, 0, 0, null);

        if (!animate || c == Double.MAX_VALUE) return;
        long now = android.os.SystemClock.uptimeMillis();
        double head = everyMs > 0 ? (now - passStart) / 1000.0 * speed
                : ((now / 1000.0 + phase) * speed) % (1 + TAIL);
        if (head > 1 + TAIL) { // пролёт закончился: следующий — через every, до тех пор кадров нет
            if (!waiting) {
                waiting = true;
                long pass = (long) ((1 + TAIL) / Math.max(.01f, speed) * 1000);
                postDelayed(nextPass, Math.max(1000, everyMs - pass));
            }
            return;
        }
        int light = Color.rgb(mix(Color.red(color)), mix(Color.green(color)), mix(Color.blue(color)));
        for (int y = 0; y < rows; y++) {
            double u = 1 - (double) y / Math.max(1, rows - 1), k = head - u;
            if (k < 0 || k >= TAIL) continue;
            double cm = Math.pow(1 - k / TAIL, 2);
            int ex = -1;
            for (int x = 0; x < cols && on(x, y, step, p, c); x++) ex = x;
            if (ex < 0 || on(ex + 1, y, step, p, c)) continue; // строка залита целиком — кромки нет
            cell(canvas, light, ex, y, step, p, cm);          // голова на кромке
            cell(canvas, light, ex - 1, y, step, p, cm * .3);  // свечение внутри
            cell(canvas, color, ex + 1, y, step, p, cm * .6 * gridAlpha); // свечение снаружи
        }
        postInvalidateDelayed(66); // ~15 кадров/с, только во время пролёта и пока вид на экране
    }

    private static boolean on(int x, int y, int step, int p, double c) {
        return x >= 0 && x * step + p / 2.0 + y * step + p / 2.0 < c;
    }

    private void cell(Canvas canvas, int col, int x, int y, int step, int p, double alpha) {
        if (x < 0 || alpha < 0.01) return;
        paint.setColor(col);
        paint.setAlpha((int) (Math.min(1, alpha) * 255));
        canvas.drawRect(x * step, y * step, x * step + p, y * step + p, paint);
    }

    private static int mix(int v) { return v + (255 - v) / 2; }
}
