package kg.vexel.tv;

import android.content.Context;
import android.content.SharedPreferences;

import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.SecureRandom;

import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;

/** Настройки ТВ и проверка паролей выхода без сервера. */
final class Config {
    private static final String P = "vexel";
    final SharedPreferences sp;

    Config(Context c) { sp = c.getSharedPreferences(P, Context.MODE_PRIVATE); }

    String server() { return sp.getString("server", ""); }
    long pcId() { return sp.getLong("pc_id", 0); }
    String token() { return sp.getString("token", ""); }
    String pcName() { return sp.getString("pc_name", ""); }
    String input() { return sp.getString("input", ""); }
    long adminUntil() { return sp.getLong("admin_until", 0); }

    boolean paired() { return !server().isEmpty() && pcId() > 0 && !token().isEmpty(); }

    boolean adminMode() { return adminUntil() > System.currentTimeMillis(); }

    void setServer(String s) { sp.edit().putString("server", s).apply(); }
    void setInput(String id) { sp.edit().putString("input", id).apply(); }
    void setAdminUntil(long t) { sp.edit().putLong("admin_until", t).apply(); }

    void savePair(long id, String name, String token, String exitHash) {
        sp.edit().putLong("pc_id", id).putString("pc_name", name).putString("token", token).putString("exit_hash", exitHash).apply();
    }

    void setExitHash(String h) {
        if (!h.equals(sp.getString("exit_hash", ""))) sp.edit().putString("exit_hash", h).apply();
    }

    void unpair() {
        sp.edit().remove("pc_id").remove("pc_name").remove("token").remove("input").apply();
    }

    /** Пароль подходит: аварийный (задан при привязке) или администратора, который уже входил на этом ТВ. */
    boolean checkLocal(String password) {
        if (verify(sp.getString("exit_hash", ""), password)) return true;
        for (String h : sp.getString("admin_hashes", "").split("\n"))
            if (verify(h, password)) return true;
        return false;
    }

    /** Пароль администратора прошёл проверку на сервере — запоминаем его хеш (до трёх). */
    void rememberAdmin(String password) {
        StringBuilder sb = new StringBuilder(hash(password, 60000));
        String[] old = sp.getString("admin_hashes", "").split("\n");
        for (int i = 0; i < old.length && i < 2; i++)
            if (!old[i].isEmpty() && !verify(old[i], password)) sb.append('\n').append(old[i]);
        sp.edit().putString("admin_hashes", sb.toString()).apply();
    }

    // --- PBKDF2-HMAC-SHA256 по байтам UTF-8 (так же, как на сервере) ---

    static boolean verify(String stored, String password) {
        if (stored == null || password == null) return false;
        String[] p = stored.split("\\$");
        if (p.length != 4 || !p[0].equals("pbkdf2-sha256")) return false;
        try {
            int iter = Integer.parseInt(p[1]);
            byte[] want = unhex(p[3]);
            byte[] got = pbkdf2(password.getBytes(StandardCharsets.UTF_8), unhex(p[2]), iter, want.length);
            return MessageDigest.isEqual(want, got);
        } catch (Exception e) {
            return false;
        }
    }

    static String hash(String password, int iter) {
        byte[] salt = new byte[16];
        new SecureRandom().nextBytes(salt);
        try {
            return "pbkdf2-sha256$" + iter + "$" + hex(salt) + "$" + hex(pbkdf2(password.getBytes(StandardCharsets.UTF_8), salt, iter, 32));
        } catch (Exception e) {
            return "";
        }
    }

    static byte[] pbkdf2(byte[] pass, byte[] salt, int iter, int len) throws Exception {
        Mac mac = Mac.getInstance("HmacSHA256");
        mac.init(new SecretKeySpec(pass, "HmacSHA256"));
        byte[] out = new byte[len];
        int blocks = (len + 31) / 32;
        for (int b = 1; b <= blocks; b++) {
            mac.update(salt);
            mac.update(new byte[]{(byte) (b >>> 24), (byte) (b >>> 16), (byte) (b >>> 8), (byte) b});
            byte[] u = mac.doFinal();
            byte[] t = u.clone();
            for (int i = 1; i < iter; i++) {
                u = mac.doFinal(u);
                for (int j = 0; j < t.length; j++) t[j] ^= u[j];
            }
            System.arraycopy(t, 0, out, (b - 1) * 32, Math.min(32, len - (b - 1) * 32));
        }
        return out;
    }

    static String hex(byte[] b) {
        StringBuilder sb = new StringBuilder();
        for (byte x : b) sb.append(String.format("%02x", x & 0xff));
        return sb.toString();
    }

    static byte[] unhex(String s) {
        byte[] b = new byte[s.length() / 2];
        for (int i = 0; i < b.length; i++) b[i] = (byte) Integer.parseInt(s.substring(i * 2, i * 2 + 2), 16);
        return b;
    }
}
