package kg.vexel.tvprobe;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.graphics.Color;
import android.media.tv.TvContract;
import android.media.tv.TvInputInfo;
import android.media.tv.TvInputManager;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.provider.Settings;
import android.view.View;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

import java.util.ArrayList;
import java.util.List;

/**
 * Проба: можно ли на этом телевизоре закрыть картинку приставки своим экраном.
 * Ничего не перехватывает: это обычное приложение, «Домой» и «Назад» работают всегда,
 * тестовая заставка сама исчезает через 20 секунд.
 */
public class MainActivity extends Activity {
    private LinearLayout list;
    private TextView info;

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        ScrollView scroll = new ScrollView(this);
        scroll.setBackgroundColor(Color.rgb(15, 42, 41));
        list = new LinearLayout(this);
        list.setOrientation(LinearLayout.VERTICAL);
        list.setPadding(dp(48), dp(32), dp(48), dp(32));
        scroll.addView(list);
        setContentView(scroll);
    }

    @Override
    protected void onResume() {
        super.onResume();
        build();
    }

    private void build() {
        list.removeAllViews();
        text("Vexel TV — проба", 30, true);
        text("Проверяем, можно ли закрыть картинку приставки экраном «Время вышло». "
                + "Ничего не блокируется: кнопки «Домой» и «Назад» работают всегда, тестовая заставка сама исчезает через 20 секунд.", 16, false);

        boolean overlay = canOverlay();
        List<TvInputInfo> inputs = inputs();
        StringBuilder sb = new StringBuilder();
        sb.append("Телевизор: ").append(Build.MANUFACTURER).append(' ').append(Build.MODEL)
                .append(" · Android ").append(Build.VERSION.RELEASE).append(" (API ").append(Build.VERSION.SDK_INT).append(")\n");
        sb.append("Показ поверх других приложений: ").append(overlay ? "разрешён" : "НЕ разрешён").append('\n');
        sb.append("Входы ТВ: ");
        if (inputs.isEmpty()) sb.append("не найдены (приложение не видит HDMI)");
        for (TvInputInfo in : inputs)
            sb.append("\n  • ").append(label(in)).append(" — ").append(typeName(in.getType())).append(" · ").append(in.getId());
        info = text(sb.toString(), 15, false);
        info.setPadding(0, dp(12), 0, dp(12));

        if (!overlay) button("Шаг 1. Разрешить показ поверх других приложений", v -> askOverlay());

        for (TvInputInfo in : inputs) {
            if (in.getType() != TvInputInfo.TYPE_HDMI && !in.isPassthroughInput()) continue;
            final String id = in.getId();
            final String name = label(in);
            button("Способ А: заставка поверх «" + name + "»", v -> testOverTv(id));
            button("Способ Б: показать «" + name + "» внутри приложения", v -> {
                Intent i = new Intent(this, HdmiActivity.class).putExtra("input", id).putExtra("name", name);
                startActivity(i);
            });
        }
        button("Заставка поверх этого экрана (без HDMI)", v -> {
            if (!canOverlay()) { toast("Сначала разрешите показ поверх других приложений"); return; }
            startOverlay(3);
        });
        button("Убрать заставку сейчас", v -> stopService(new Intent(this, OverlayService.class)));

        text("\nКак проверить", 20, true);
        text("1. Подключите приставку к HDMI и включите её.\n"
                + "2. Нажмите «Способ А» для нужного входа. ТВ переключится на приставку. Через 10 секунд справа вверху должна появиться плашка «Осталось 5 минут», "
                + "через 20 секунд — весь экран «Время вышло» на 20 секунд.\n"
                + "3. Вернитесь сюда и нажмите «Способ Б»: картинка приставки откроется внутри приложения, дальше то же самое.\n"
                + "4. Сфотографируйте этот экран и напишите, какой способ показал заставку поверх игры.", 15, false);
        text("\nКак выйти", 20, true);
        text("• Кнопка «Домой» или «Назад» на пульте — всегда работает.\n"
                + "• Заставка не перехватывает пульт и сама исчезает через 20 секунд.\n"
                + "• Если что-то зависло — выключите ТВ из розетки на 10 секунд.\n"
                + "• Удалить: Настройки → Приложения → Vexel TV проба → Удалить.", 15, false);

        if (list.getChildCount() > 0) focusFirstButton();
    }

    private void testOverTv(String inputId) {
        if (!canOverlay()) { toast("Сначала разрешите показ поверх других приложений (шаг 1)"); return; }
        startOverlay(10);
        try {
            startActivity(new Intent(Intent.ACTION_VIEW, TvContract.buildChannelUriForPassthroughInput(inputId)));
        } catch (Exception e) {
            toast("Телевизор не дал переключить вход: " + e.getClass().getSimpleName() + ". Переключите на приставку пультом — заставка всё равно появится.");
        }
    }

    private void startOverlay(int delaySec) {
        Intent i = new Intent(this, OverlayService.class).putExtra("delay", delaySec);
        if (Build.VERSION.SDK_INT >= 26) startForegroundService(i); else startService(i);
        toast("Плашка через " + delaySec + " с, заставка через " + (delaySec + 10) + " с");
    }

    private void askOverlay() {
        try {
            startActivity(new Intent(Settings.ACTION_MANAGE_OVERLAY_PERMISSION, Uri.parse("package:" + getPackageName())));
        } catch (Exception e) {
            info.append("\n\nНа этом ТВ нет экрана разрешения. Выдайте его с компьютера:\n"
                    + "adb shell appops set " + getPackageName() + " SYSTEM_ALERT_WINDOW allow");
        }
    }

    private boolean canOverlay() {
        return Build.VERSION.SDK_INT < 23 || Settings.canDrawOverlays(this);
    }

    private List<TvInputInfo> inputs() {
        List<TvInputInfo> out = new ArrayList<>();
        try {
            TvInputManager m = (TvInputManager) getSystemService(Context.TV_INPUT_SERVICE);
            if (m != null) out.addAll(m.getTvInputList());
        } catch (Exception ignored) { }
        return out;
    }

    private String label(TvInputInfo in) {
        try {
            CharSequence l = in.loadLabel(this);
            if (l != null && l.length() > 0) return l.toString();
        } catch (Exception ignored) { }
        return in.getId();
    }

    private static String typeName(int t) {
        switch (t) {
            case TvInputInfo.TYPE_HDMI: return "HDMI";
            case TvInputInfo.TYPE_TUNER: return "тюнер";
            case TvInputInfo.TYPE_COMPONENT: return "компонентный";
            case TvInputInfo.TYPE_COMPOSITE: return "композитный";
            case TvInputInfo.TYPE_DISPLAY_PORT: return "DisplayPort";
            case TvInputInfo.TYPE_VGA: return "VGA";
            default: return "другой (" + t + ")";
        }
    }

    private TextView text(String s, int sp, boolean bold) {
        TextView t = new TextView(this);
        t.setText(s);
        t.setTextSize(sp);
        t.setTextColor(Color.rgb(234, 236, 230));
        if (bold) t.setTypeface(null, android.graphics.Typeface.BOLD);
        t.setPadding(0, dp(4), 0, dp(4));
        list.addView(t);
        return t;
    }

    private void button(String s, View.OnClickListener l) {
        Button b = new Button(this);
        b.setText(s);
        b.setAllCaps(false);
        b.setTextSize(17);
        b.setOnClickListener(l);
        LinearLayout.LayoutParams p = new LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        p.topMargin = dp(6);
        list.addView(b, p);
    }

    private void focusFirstButton() {
        for (int i = 0; i < list.getChildCount(); i++)
            if (list.getChildAt(i) instanceof Button) { list.getChildAt(i).requestFocus(); return; }
    }

    private void toast(String s) { Toast.makeText(this, s, Toast.LENGTH_LONG).show(); }

    private int dp(int v) { return (int) (v * getResources().getDisplayMetrics().density); }
}
