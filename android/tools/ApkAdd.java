// Добавляет файлы в APK, сохраняя исходный метод сжатия существующих записей
// (resources.arsc должен остаться STORED). Запуск: java ApkAdd.java in.apk out.apk file=entry ...
import java.io.*;
import java.nio.file.*;
import java.util.*;
import java.util.zip.*;

public class ApkAdd {
    public static void main(String[] a) throws IOException {
        if (a.length < 3) { System.err.println("usage: ApkAdd in.apk out.apk file[=entry]..."); System.exit(2); }
        Map<String, Path> add = new LinkedHashMap<>();
        for (int i = 2; i < a.length; i++) {
            int eq = a[i].indexOf('=');
            Path p = Paths.get(eq >= 0 ? a[i].substring(0, eq) : a[i]);
            add.put(eq >= 0 ? a[i].substring(eq + 1) : p.getFileName().toString(), p);
        }
        try (ZipFile in = new ZipFile(a[0]);
             ZipOutputStream out = new ZipOutputStream(new BufferedOutputStream(Files.newOutputStream(Paths.get(a[1]))))) {
            Enumeration<? extends ZipEntry> en = in.entries();
            while (en.hasMoreElements()) {
                ZipEntry e = en.nextElement();
                if (add.containsKey(e.getName())) continue;
                byte[] data;
                try (InputStream is = in.getInputStream(e)) { data = is.readAllBytes(); }
                put(out, e.getName(), data, e.getMethod() == ZipEntry.STORED);
            }
            // .so храним несжатыми: так Android может грузить их прямо из APK
            for (Map.Entry<String, Path> m : add.entrySet())
                put(out, m.getKey(), Files.readAllBytes(m.getValue()), m.getKey().endsWith(".so"));
        }
    }

    static void put(ZipOutputStream out, String name, byte[] data, boolean stored) throws IOException {
        ZipEntry ne = new ZipEntry(name);
        ne.setTime(315532800000L); // 1980-01-01: воспроизводимость
        if (stored) {
            CRC32 crc = new CRC32(); crc.update(data);
            ne.setMethod(ZipEntry.STORED); ne.setSize(data.length); ne.setCompressedSize(data.length); ne.setCrc(crc.getValue());
        }
        out.putNextEntry(ne); out.write(data); out.closeEntry();
    }
}
