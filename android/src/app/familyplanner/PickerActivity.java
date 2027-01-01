package app.familyplanner;

import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.Intent;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.provider.Settings;

/**
 * Error messages are English keys: Go translates them into the interface language.
 * A transparent helper activity: it requests file access, opens the system folder
 * picker and returns the result to Storage. It is separate so that it does not inherit
 * from GioActivity and does not depend on its internals.
 */
public final class PickerActivity extends Activity {
    private static final int REQ_ALL_FILES = 41;
    private static final int REQ_TREE = 42;
    private static final int REQ_LEGACY = 43;

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        if (state != null) return; // recreated by the system: the request is already in progress
        if (Storage.hasAccess(this)) launchTreePicker();
        else requestAccess();
    }

    private void requestAccess() {
        if (Build.VERSION.SDK_INT >= 30) {
            try {
                startActivityForResult(new Intent(Settings.ACTION_MANAGE_APP_ALL_FILES_ACCESS_PERMISSION,
                        Uri.parse("package:" + getPackageName())), REQ_ALL_FILES);
            } catch (ActivityNotFoundException e) {
                startActivityForResult(new Intent(Settings.ACTION_MANAGE_ALL_FILES_ACCESS_PERMISSION), REQ_ALL_FILES);
            }
        } else {
            requestPermissions(new String[]{android.Manifest.permission.WRITE_EXTERNAL_STORAGE,
                    android.Manifest.permission.READ_EXTERNAL_STORAGE}, REQ_LEGACY);
        }
    }

    private void afterAccess() {
        if (Storage.hasAccess(this)) launchTreePicker();
        else done("error", "Without file access the app cannot work with the sync folder.");
    }

    private void launchTreePicker() {
        try {
            startActivityForResult(new Intent(Intent.ACTION_OPEN_DOCUMENT_TREE), REQ_TREE);
        } catch (ActivityNotFoundException e) {
            done("error", "The device has no system folder picker");
        }
    }

    @Override
    public void onRequestPermissionsResult(int requestCode, String[] permissions, int[] grantResults) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults);
        if (requestCode == REQ_LEGACY) afterAccess();
    }

    @Override
    protected void onActivityResult(int requestCode, int resultCode, Intent data) {
        super.onActivityResult(requestCode, resultCode, data);
        if (requestCode == REQ_ALL_FILES) { afterAccess(); return; }
        if (requestCode != REQ_TREE) return;
        if (resultCode != RESULT_OK || data == null || data.getData() == null) { done("cancel", ""); return; }
        String path = Storage.treeUriToPath(data.getData());
        if (path == null || !new java.io.File(path).isDirectory()) {
            done("error", "This folder is not available as a regular device folder. Choose a folder in internal storage or on an SD card.");
            return;
        }
        done("done", path);
    }

    private void done(String state, String value) {
        Storage.finish(state, value);
        finish();
    }
}
