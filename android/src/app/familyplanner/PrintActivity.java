package app.familyplanner;

import android.app.Activity;
import android.os.Bundle;
import android.os.CancellationSignal;
import android.os.ParcelFileDescriptor;
import android.print.PageRange;
import android.print.PrintAttributes;
import android.print.PrintDocumentAdapter;
import android.print.PrintDocumentInfo;
import android.print.PrintManager;

import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;

/**
 * A transparent activity that hands the finished PDF (one A4 sheet) to Android system printing.
 * PrintManager requires an activity context, so printing is started from here rather than
 * from GioActivity directly. The activity closes when the system is done with the document.
 */
public final class PrintActivity extends Activity {
    static final String EXTRA_PATH = "path";
    static final String EXTRA_NAME = "name";
    static final String EXTRA_LANDSCAPE = "landscape";

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        if (state != null) return; // recreated by the system: printing is already in progress
        final String path = getIntent().getStringExtra(EXTRA_PATH);
        final String name = getIntent().getStringExtra(EXTRA_NAME);
        boolean landscape = getIntent().getBooleanExtra(EXTRA_LANDSCAPE, false);
        PrintManager pm = (PrintManager) getSystemService(PRINT_SERVICE);
        if (pm == null || path == null) { finish(); return; }
        PrintAttributes attrs = new PrintAttributes.Builder()
                .setMediaSize(landscape ? PrintAttributes.MediaSize.ISO_A4.asLandscape() : PrintAttributes.MediaSize.ISO_A4.asPortrait())
                .setColorMode(PrintAttributes.COLOR_MODE_MONOCHROME)
                .setMinMargins(PrintAttributes.Margins.NO_MARGINS)
                .build();
        pm.print(name, new PdfAdapter(path, name), attrs);
    }

    private final class PdfAdapter extends PrintDocumentAdapter {
        private final String path, name;

        PdfAdapter(String path, String name) { this.path = path; this.name = name; }

        @Override
        public void onLayout(PrintAttributes oldAttrs, PrintAttributes newAttrs, CancellationSignal cancel,
                             LayoutResultCallback cb, Bundle extras) {
            if (cancel.isCanceled()) { cb.onLayoutCancelled(); return; }
            PrintDocumentInfo info = new PrintDocumentInfo.Builder(name)
                    .setContentType(PrintDocumentInfo.CONTENT_TYPE_DOCUMENT)
                    .setPageCount(1)
                    .build();
            cb.onLayoutFinished(info, !newAttrs.equals(oldAttrs));
        }

        @Override
        public void onWrite(PageRange[] pages, ParcelFileDescriptor dest, CancellationSignal cancel, WriteResultCallback cb) {
            try (InputStream in = new FileInputStream(path);
                 OutputStream out = new FileOutputStream(dest.getFileDescriptor())) {
                byte[] buf = new byte[16384];
                int n;
                while ((n = in.read(buf)) > 0) {
                    if (cancel.isCanceled()) { cb.onWriteCancelled(); return; }
                    out.write(buf, 0, n);
                }
                cb.onWriteFinished(new PageRange[]{PageRange.ALL_PAGES});
            } catch (IOException e) {
                cb.onWriteFailed(e.getMessage());
            }
        }

        @Override
        public void onFinish() { finish(); }
    }
}
