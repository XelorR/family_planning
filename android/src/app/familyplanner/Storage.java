package app.familyplanner;

import android.Manifest;
import android.content.ContentResolver;
import android.content.ContentValues;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.media.MediaScannerConnection;
import android.net.Uri;
import android.os.Build;
import android.os.Environment;
import android.provider.DocumentsContract;
import android.provider.MediaStore;

import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.util.Locale;

/**
 * Вызывается из Go через JNI: Storage.call(context, метод, jsonАргументы) → JSON (только ASCII).
 *   pick     — открыть PickerActivity (доступ к файлам + системный выбор папки);
 *   pollPick — {"state":"pending"|"done"|"cancel"|"error", ...};
 *   downloadsDir, appFilesDir — папки для сохранения PDF; scan — показать файл в «Файлах»;
 * print    — открыть системный диалог печати (PrintActivity) для готового PDF;
 * saveDownload — положить готовый PDF в «Загрузки» через MediaStore (Android 10+, без разрешений);
 * locale   — язык системы (BCP 47), чтобы интерфейс по умолчанию говорил на нём.
 * Сообщения об ошибках — английские ключи (message) и подробности (detail): Go переводит.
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
                    finish("error", "Could not open the folder picker");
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
                        default:        return "{\"state\":\"error\",\"message\":" + quote("Folder picking was not started") + "}";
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
                    return "{\"state\":\"error\",\"message\":" + quote("The file to print was not found") + "}";
                try {
                    ctx.startActivity(new Intent(ctx, PrintActivity.class)
                            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                            .putExtra(PrintActivity.EXTRA_PATH, path)
                            .putExtra(PrintActivity.EXTRA_NAME, name == null ? "Plan" : name)
                            .putExtra(PrintActivity.EXTRA_LANDSCAPE, jsonBool(argsJson, "landscape")));
                } catch (RuntimeException e) {
                    return "{\"state\":\"error\",\"message\":" + quote("Could not open printing") + ",\"detail\":" + quote(String.valueOf(e.getMessage())) + "}";
                }
                return "{\"state\":\"ok\"}";
            }
            case "saveDownload": {
                if (Build.VERSION.SDK_INT < 29) return "{\"state\":\"unsupported\"}";
                String path = jsonString(argsJson, "path");
                String name = jsonString(argsJson, "name");
                if (path == null || name == null || !new File(path).isFile())
                    return "{\"state\":\"error\",\"message\":" + quote("The file to save was not found") + "}";
                try {
                    return "{\"state\":\"ok\",\"path\":" + quote(saveToDownloads(ctx, path, name)) + "}";
                } catch (IOException | RuntimeException e) {
                    return "{\"state\":\"error\",\"message\":" + quote("Could not save to Downloads") + ",\"detail\":" + quote(String.valueOf(e.getMessage())) + "}";
                }
            }
            case "locale":
                return "{\"tag\":" + quote(Locale.getDefault().toLanguageTag()) + "}";
            default:
                return "{\"state\":\"error\",\"message\":" + quote("Unknown method") + ",\"detail\":" + quote(method) + "}";
        }
    }

    /** Копия файла в общую папку Download через MediaStore (Android 10+). */
    static String saveToDownloads(Context ctx, String path, String name) throws IOException {
        ContentResolver cr = ctx.getContentResolver();
        ContentValues v = new ContentValues();
        v.put(MediaStore.MediaColumns.DISPLAY_NAME, name);
        v.put(MediaStore.MediaColumns.MIME_TYPE, "application/pdf");
        v.put(MediaStore.MediaColumns.RELATIVE_PATH, Environment.DIRECTORY_DOWNLOADS);
        v.put(MediaStore.MediaColumns.IS_PENDING, 1);
        Uri uri = cr.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, v);
        if (uri == null) throw new IOException("MediaStore insert failed");
        try (InputStream in = new FileInputStream(path); OutputStream out = cr.openOutputStream(uri)) {
            if (out == null) throw new IOException("MediaStore stream unavailable");
            byte[] buf = new byte[16384];
            int n;
            while ((n = in.read(buf)) > 0) out.write(buf, 0, n);
        } catch (IOException | RuntimeException e) {
            cr.delete(uri, null, null);
            throw e;
        }
        v.clear();
        v.put(MediaStore.MediaColumns.IS_PENDING, 0);
        cr.update(uri, v, null, null);
        return Environment.DIRECTORY_DOWNLOADS + "/" + name;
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
