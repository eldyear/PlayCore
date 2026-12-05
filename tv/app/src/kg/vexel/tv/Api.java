package kg.vexel.tv;

import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;

/** Запросы к серверу Vexel (вызывать не из главного потока). */
final class Api {
    static final class Fail extends Exception {
        final int code;
        Fail(int code, String msg) { super(msg); this.code = code; }
    }

    private Api() { }

    static JSONObject get(String base, String path, String token) throws Exception {
        return call("GET", base, path, token, null);
    }

    static JSONObject post(String base, String path, String token, JSONObject body) throws Exception {
        return call("POST", base, path, token, body);
    }

    private static JSONObject call(String method, String base, String path, String token, JSONObject body) throws Exception {
        HttpURLConnection c = (HttpURLConnection) new URL(trim(base) + path).openConnection();
        c.setConnectTimeout(4000);
        c.setReadTimeout(6000);
        c.setRequestMethod(method);
        if (token != null && !token.isEmpty()) c.setRequestProperty("X-PC-Token", token);
        if (body != null) {
            c.setDoOutput(true);
            c.setRequestProperty("Content-Type", "application/json");
            try (OutputStream o = c.getOutputStream()) { o.write(body.toString().getBytes(StandardCharsets.UTF_8)); }
        }
        int code = c.getResponseCode();
        InputStream in = code >= 400 ? c.getErrorStream() : c.getInputStream();
        String text = "";
        if (in != null) {
            ByteArrayOutputStream bo = new ByteArrayOutputStream();
            byte[] buf = new byte[8192];
            int n;
            while ((n = in.read(buf)) > 0) bo.write(buf, 0, n);
            in.close();
            text = bo.toString("UTF-8");
        }
        c.disconnect();
        JSONObject j;
        try { j = new JSONObject(text.isEmpty() ? "{}" : text); } catch (Exception e) { j = new JSONObject(); }
        if (code >= 400) throw new Fail(code, j.optString("error", "Ошибка сервера " + code));
        return j;
    }

    static String trim(String s) {
        s = s.trim();
        while (s.endsWith("/")) s = s.substring(0, s.length() - 1);
        if (!s.startsWith("http://") && !s.startsWith("https://")) s = "http://" + s;
        return s;
    }
}
