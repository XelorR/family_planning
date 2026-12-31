package app.familyplanner;

import android.Manifest;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.media.MediaScannerConnection;
import android.net.Uri;
import android.os.Build;
import android.os.Environment;
import android.provider.DocumentsContract;

import java.io.File;

/**
 * Вызывается из Go через JNI: Storage.call(context, метод, jsonАргументы) → JSON (только ASCII).
 *   pick     — открыть PickerActivity (доступ к файлам + системный выбор папки);
 *   pollPick — {"state":"pending"|"done"|"cancel"|"error", ...};
 *   downloadsDir, appFilesDir — папки для сохранения PDF; scan — показать файл в «Файлах»;
 *   print    — открыть системный диалог печати (PrintActivity) для готового PDF.
 * Сами файлы Go читает и пишет напрямую по пути: нужен «Доступ ко всем файлам» (Android 11+)
 * или WRITE_EXTERNAL_STORAGE (Android 8–10). Разрешение переживает перезагрузку.
 */
public final class Storage {
    private static final Object lock = new Object();
    private static String state = "idle";
    private static String result = "";

    private Storage() {}

    public static String call(Context ctx, String method, String argsJson) {
        switch (method) {
            case "pick":
                synchronized (lock) { state = "pending"; result = ""; }
                try {
                    ctx.startActivity(new Intent(ctx, PickerActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
                } catch (RuntimeException e) {
                    finish("error", "Не удалось открыть выбор папки: " + e.getMessage());
                }
                return "{}";
            case "pollPick":
                synchronized (lock) {
                    String s = state, r = result;
                    if (!"pending".equals(s)) { state = "idle"; result = ""; }
                    switch (s) {
                        case "pending": return "{\"state\":\"pending\"}";
                        case "done":    return "{\"state\":\"done\",\"path\":" + quote(r) + "}";
                        case "cancel":  return "{\"state\":\"cancel\"}";
                        case "error":   return "{\"state\":\"error\",\"message\":" + quote(r) + "}";
                        default:        return "{\"state\":\"error\",\"message\":" + quote("Выбор папки не запущен") + "}";
                    }
                }
            case "hasAccess":
                return hasAccess(ctx) ? "{\"ok\":true}" : "{\"ok\":false}";
            case "downloadsDir": {
                File d = Environment.getExternalStoragePublicDirectory(Environment.DIRECTORY_DOWNLOADS);
                return "{\"path\":" + quote(d == null || !hasAccess(ctx) ? "" : d.getAbsolutePath()) + "}";
            }
            case "appFilesDir": {
                File d = ctx.getExternalFilesDir(Environment.DIRECTORY_DOCUMENTS);
                return "{\"path\":" + quote(d == null ? "" : d.getAbsolutePath()) + "}";
            }
            case "scan": {
                String path = jsonString(argsJson, "path");
                if (path != null) MediaScannerConnection.scanFile(ctx, new String[]{path}, new String[]{"application/pdf"}, null);
                return "{}";
            }
            case "print": {
                String path = jsonString(argsJson, "path");
                String name = jsonString(argsJson, "name");
                if (path == null || !new File(path).isFile())
                    return "{\"state\":\"error\",\"message\":" + quote("Файл для печати не найден") + "}";
                try {
                    ctx.startActivity(new Intent(ctx, PrintActivity.class)
                            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                            .putExtra(PrintActivity.EXTRA_PATH, path)
                            .putExtra(PrintActivity.EXTRA_NAME, name == null ? "План" : name)
                            .putExtra(PrintActivity.EXTRA_LANDSCAPE, jsonBool(argsJson, "landscape")));
                } catch (RuntimeException e) {
                    return "{\"state\":\"error\",\"message\":" + quote("Не удалось открыть печать: " + e.getMessage()) + "}";
                }
                return "{\"state\":\"ok\"}";
            }
            default:
                return "{\"state\":\"error\",\"message\":" + quote("Неизвестный метод: " + method) + "}";
        }
    }

    static void finish(String s, String r) {
        synchronized (lock) { state = s; result = r == null ? "" : r; }
    }

    static boolean hasAccess(Context c) {
        if (Build.VERSION.SDK_INT >= 30) return Environment.isExternalStorageManager();
        return c.checkSelfPermission(Manifest.permission.WRITE_EXTERNAL_STORAGE) == PackageManager.PERMISSION_GRANTED;
    }

    /** content://com.android.externalstorage.documents/tree/primary:Sync/Семья → /storage/emulated/0/Sync/Семья */
    static String treeUriToPath(Uri tree) {
        if (!"com.android.externalstorage.documents".equals(tree.getAuthority())) return null;
        String docId = DocumentsContract.getTreeDocumentId(tree);
        int c = docId.indexOf(':');
        if (c < 0) return null;
        String vol = docId.substring(0, c), rel = docId.substring(c + 1);
        File base = "primary".equalsIgnoreCase(vol) ? Environment.getExternalStorageDirectory() : new File("/storage/" + vol);
        return rel.isEmpty() ? base.getAbsolutePath() : new File(base, rel).getAbsolutePath();
    }

    /** Значение строкового поля из плоского JSON от Go (только ASCII, \\uXXXX). */
    static String jsonString(String json, String key) {
        if (json == null) return null;
        try {
            org.json.JSONObject o = new org.json.JSONObject(json);
            return o.has(key) ? o.getString(key) : null;
        } catch (org.json.JSONException e) {
            return null;
        }
    }

    static boolean jsonBool(String json, String key) {
        try {
            return json != null && new org.json.JSONObject(json).optBoolean(key, false);
        } catch (org.json.JSONException e) {
            return false;
        }
    }

    /** JSON-строка; всё вне печатного ASCII — как \\uXXXX. */
    static String quote(String s) {
        StringBuilder b = new StringBuilder(s.length() + 16).append('"');
        for (int i = 0; i < s.length(); i++) {
            char ch = s.charAt(i);
            if (ch == '"' || ch == '\\') b.append('\\').append(ch);
            else if (ch < 0x20 || ch > 0x7e) b.append(String.format("\\u%04x", (int) ch));
            else b.append(ch);
        }
        return b.append('"').toString();
    }
}
