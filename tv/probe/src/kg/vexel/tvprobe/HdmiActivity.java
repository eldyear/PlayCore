package kg.vexel.tvprobe;

import android.app.Activity;
import android.graphics.Color;
import android.media.tv.TvContract;
import android.media.tv.TvView;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.view.Gravity;
import android.view.View;
import android.view.WindowManager;
import android.widget.FrameLayout;
import android.widget.TextView;

/**
 * Способ Б: картинка приставки внутри нашего приложения (TvView), заставка — наш же слой сверху.
 * «Назад» закрывает экран.
 */
public class HdmiActivity extends Activity {
    private final Handler h = new Handler(Looper.getMainLooper());
    private final TextView[] countdown = new TextView[1];
    private FrameLayout root;
    private TextView status;
    private View plate, lock;

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        String input = getIntent().getStringExtra("input");
        root = new FrameLayout(this);
        root.setBackgroundColor(Color.BLACK);
        TvView tv = new TvView(this);
        root.addView(tv, new FrameLayout.LayoutParams(FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT));
        status = new TextView(this);
        status.setTextColor(Color.WHITE);
        status.setTextSize(16);
        status.setBackgroundColor(Color.argb(160, 0, 0, 0));
        status.setPadding(24, 12, 24, 12);
        root.addView(status, new FrameLayout.LayoutParams(FrameLayout.LayoutParams.WRAP_CONTENT, FrameLayout.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM | Gravity.START));
        setContentView(root);
        say("Способ Б: подключаемся к «" + getIntent().getStringExtra("name") + "»… «Назад» — выйти");

        tv.setCallback(new TvView.TvInputCallback() {
            @Override public void onConnectionFailed(String id) { say("Не удалось подключиться к входу — способ Б на этом ТВ не работает. «Назад» — выйти"); }
            @Override public void onDisconnected(String id) { say("Вход отключился. «Назад» — выйти"); }
            @Override public void onVideoAvailable(String id) { say("Картинка есть. Через 10 с — плашка, через 20 с — заставка. «Назад» — выйти"); }
            @Override public void onVideoUnavailable(String id, int reason) { say("Нет картинки (причина " + reason + "). Приставка включена? «Назад» — выйти"); }
        });
        try {
            tv.tune(input, TvContract.buildChannelUriForPassthroughInput(input));
        } catch (Exception e) {
            say("Телевизор не дал открыть вход: " + e.getClass().getSimpleName() + ". «Назад» — выйти");
        }

        h.postDelayed(() -> { plate = Screens.plate(this); root.addView(plate, Screens.topRight(this)); }, 10000);
        h.postDelayed(() -> root.removeView(plate), 18000);
        h.postDelayed(() -> {
            lock = Screens.lock(this, countdown);
            root.addView(lock, new FrameLayout.LayoutParams(FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT));
        }, 20000);
        for (int s = 20; s >= 0; s--) {
            final int left = s;
            h.postDelayed(() -> { if (countdown[0] != null) countdown[0].setText("Исчезнет через " + left + " с"); }, 20000 + (20 - s) * 1000L);
        }
        h.postDelayed(() -> root.removeView(lock), 40000);
    }

    private void say(String s) { status.setText(s); }

    @Override
    protected void onDestroy() {
        h.removeCallbacksAndMessages(null);
        super.onDestroy();
    }
}
