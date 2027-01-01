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
 * Called from Go via JNI: Storage.call(context, method, jsonArgs) → JSON (ASCII only).
 *   pick     — open PickerActivity (file access + system folder picker);
 *   pollPick — {"state":"pending"|"done"|"cancel"|"error", ...};
 *   downloadsDir, appFilesDir — folders for saving PDFs; scan — show a file in "Files";
 * print    — open the system print dialog (PrintActivity) for a finished PDF;
 * saveDownload — put a finished PDF into Downloads via MediaStore (Android 10+, no permissions);
 * locale   — the system language (BCP 47), so the interface uses it by default.
 * Error messages are English keys (message) plus details (detail): Go translates them.
 * Go reads and writes the files themselves directly by path: this needs "All files access"
 * (Android 11+) or WRITE_EXTERNAL_STORAGE (Android 8–10). The permission survives a reboot.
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

    /** Copies a file into the shared Download folder via MediaStore (Android 10+). */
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

    /** content://com.android.externalstorage.documents/tree/primary:Sync/Family → /storage/emulated/0/Sync/Family */
    static String treeUriToPath(Uri tree) {
        if (!"com.android.externalstorage.documents".equals(tree.getAuthority())) return null;
        String docId = DocumentsContract.getTreeDocumentId(tree);
        int c = docId.indexOf(':');
        if (c < 0) return null;
        String vol = docId.substring(0, c), rel = docId.substring(c + 1);
        File base = "primary".equalsIgnoreCase(vol) ? Environment.getExternalStorageDirectory() : new File("/storage/" + vol);
        return rel.isEmpty() ? base.getAbsolutePath() : new File(base, rel).getAbsolutePath();
    }

    /** Value of a string field from flat JSON sent by Go (ASCII only, \\uXXXX). */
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

    /** A JSON string; everything outside printable ASCII becomes \\uXXXX. */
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
