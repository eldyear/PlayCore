package kg.vexel.tvprobe;

import android.content.Context;
import android.graphics.Color;
import android.graphics.Typeface;
import android.view.Gravity;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.TextView;

/** Тестовые экраны: плашка «Осталось 5 минут» и заставка «Время вышло». */
final class Screens {
    static final int PLAY = Color.rgb(64, 200, 190);
    static final int WARN = Color.rgb(255, 112, 48);
    static final int FLOOR = Color.rgb(15, 42, 41);

    private Screens() { }

    static TextView plate(Context c) {
        TextView t = new TextView(c);
        t.setText("Осталось 5 минут");
        t.setTextSize(26);
        t.setTypeface(null, Typeface.BOLD);
        t.setTextColor(FLOOR);
        t.setBackgroundColor(PLAY);
        int p = dp(c, 20);
        t.setPadding(p, p / 2, p, p / 2);
        return t;
    }

    /** Заставка; countdown — поле, куда писать «исчезнет через N с». */
    static LinearLayout lock(Context c, TextView[] countdown) {
        LinearLayout l = new LinearLayout(c);
        l.setOrientation(LinearLayout.VERTICAL);
        l.setGravity(Gravity.CENTER_VERTICAL);
        l.setBackgroundColor(WARN);
        int p = dp(c, 64);
        l.setPadding(p, p, p, p);
        TextView big = new TextView(c);
        big.setText("PS-1");
        big.setTextSize(120);
        big.setTypeface(null, Typeface.BOLD);
        big.setTextColor(FLOOR);
        TextView title = new TextView(c);
        title.setText("Время вышло");
        title.setTextSize(40);
        title.setTypeface(null, Typeface.BOLD);
        title.setTextColor(FLOOR);
        TextView hint = new TextView(c);
        hint.setText("Продлить можно у администратора. Это проба Vexel: экран сам исчезнет.");
        hint.setTextSize(20);
        hint.setTextColor(FLOOR);
        countdown[0] = new TextView(c);
        countdown[0].setTextSize(18);
        countdown[0].setTextColor(FLOOR);
        countdown[0].setPadding(0, dp(c, 16), 0, 0);
        l.addView(big);
        l.addView(title);
        l.addView(hint);
        l.addView(countdown[0]);
        return l;
    }

    static FrameLayout.LayoutParams topRight(Context c) {
        FrameLayout.LayoutParams p = new FrameLayout.LayoutParams(FrameLayout.LayoutParams.WRAP_CONTENT, FrameLayout.LayoutParams.WRAP_CONTENT, Gravity.TOP | Gravity.END);
        p.topMargin = p.rightMargin = dp(c, 32);
        return p;
    }

    static int dp(Context c, int v) { return (int) (v * c.getResources().getDisplayMetrics().density); }
}
