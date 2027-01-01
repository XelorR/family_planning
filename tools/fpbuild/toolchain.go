package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ---------------------------------------------------------------- gogio

func (b *Build) ensureGogio() error {
	if b.gogio != "" {
		return nil
	}
	e, err := b.lock.must("gogio")
	if err != nil {
		return err
	}
	if e.Version == "" {
		return fail("версия gogio не закреплена. Выполните: ./build.sh --pin")
	}
	gomod, _ := os.ReadFile(filepath.Join(b.Root, "go.mod"))
	if !strings.Contains(string(gomod), "gioui.org v") {
		return fail("gioui.org не закреплён в go.mod. Выполните: ./build.sh --pin")
	}
	bin := filepath.Join(b.Tools, "bin")
	path := filepath.Join(bin, exe("gogio"))
	stamp := filepath.Join(bin, ".gogio-version")
	if v, _ := os.ReadFile(stamp); string(v) != e.Version || !exists(path) {
		logf("Устанавливаю gogio %s в .tools/bin", e.Version)
		os.MkdirAll(bin, 0o755)
		if err := run(cmdOpt{dir: b.Tools, env: []string{"GOBIN=" + bin}}, "go", "install", "gioui.org/cmd/gogio@"+e.Version); err != nil {
			return fail("go install gogio не удался")
		}
		os.WriteFile(stamp, []byte(e.Version), 0o644)
	}
	b.gogio = path
	return nil
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// cleanSyso: gogio кладёт ресурс Windows (.syso) в папку пакета; Go определяет платформу
// файла по имени до первой точки, поэтому имя с версией попадает во все сборки и ломает
// компоновку под Android. Чистим до и после каждого шага.
func (b *Build) cleanSyso() {
	m, _ := filepath.Glob(filepath.Join(b.Root, "cmd", "familyplanner", "*.syso"))
	for _, f := range m {
		logf("Удаляю сгенерированный ресурс: %s", filepath.Base(f))
		os.Remove(f)
	}
}

// ---------------------------------------------------------------- JDK

func jdkLockName() (string, bool) {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "linux/amd64":
		return "jdk-linux-x64", true
	case "darwin/arm64":
		return "jdk-mac-aarch64", true
	case "darwin/amd64":
		return "jdk-mac-x64", true
	case "windows/amd64", "windows/arm64": // Windows на ARM запускает x64 JDK в эмуляции
		return "jdk-windows-x64", true
	}
	return "", false
}

func (b *Build) ensureJDK() error {
	if b.javaHome != "" {
		return nil
	}
	if b.O.FDroid { // F-Droid: JDK из окружения сборочного сервера
		b.javaHome = os.Getenv("JAVA_HOME")
		if b.javaHome == "" && !lookPath("javac") {
			return fail("--fdroid: нет JAVA_HOME и javac в PATH")
		}
		return nil
	}
	name, ok := jdkLockName()
	if !ok {
		return skip("Android SDK не выпускается для %s/%s — соберите APK на Linux x86-64, macOS или Windows", runtime.GOOS, runtime.GOARCH)
	}
	e, err := b.lock.must(name)
	if err != nil {
		return err
	}
	dir := filepath.Join(b.Tools, "jdk-"+e.Version+"-"+runtime.GOOS)
	home := dir
	if runtime.GOOS == "darwin" {
		home = filepath.Join(dir, "Contents", "Home")
	}
	if !exists(filepath.Join(dir, ".fp-ok")) {
		f, err := b.fetch(name)
		if err != nil {
			return err
		}
		os.RemoveAll(dir)
		if err := extract(f, dir, 1); err != nil {
			return fail("не удалось распаковать JDK: %v", err)
		}
		os.WriteFile(filepath.Join(dir, ".fp-ok"), nil, 0o644)
	}
	b.javaHome = home
	return nil
}

func (b *Build) java(tool string) string {
	if b.javaHome == "" {
		return exe(tool)
	}
	return filepath.Join(b.javaHome, "bin", exe(tool))
}

// javaEnv — переменные для gogio, sdkmanager, d8, apksigner.
func (b *Build) javaEnv() []string {
	if b.javaHome == "" {
		return nil
	}
	return []string{"JAVA_HOME=" + b.javaHome, "PATH=" + filepath.Join(b.javaHome, "bin") + string(os.PathListSeparator) + os.Getenv("PATH")}
}

// ---------------------------------------------------------------- Android SDK

func cmdlineToolsLockName() string {
	switch runtime.GOOS {
	case "darwin":
		return "android-cmdline-tools-mac"
	case "windows":
		return "android-cmdline-tools-win"
	}
	return "android-cmdline-tools-linux"
}

func (b *Build) ensureAndroidSDK() error {
	if b.sdk != "" {
		return nil
	}
	bt, _ := b.lock.must("android-build-tools")
	plat, _ := b.lock.must("android-platform")
	ndk, _ := b.lock.must("android-ndk")
	if b.O.FDroid {
		// F-Droid: SDK и NDK даёт сборочный сервер (поле ndk: в рецепте).
		sdk := firstEnv("ANDROID_HOME", "ANDROID_SDK_ROOT")
		if sdk == "" {
			return fail("--fdroid: не задан ANDROID_HOME")
		}
		b.sdk = sdk
		b.ndkRoot = firstEnv("ANDROID_NDK_HOME", "ANDROID_NDK_ROOT", "ANDROID_NDK")
		if b.ndkRoot == "" {
			b.ndkRoot = filepath.Join(sdk, "ndk", ndk.Version)
		}
		b.btDir = filepath.Join(sdk, "build-tools", bt.Version)
		for _, p := range []string{filepath.Join(b.btDir, exe("aapt2")), filepath.Join(sdk, "platforms", plat.Version, "android.jar"), filepath.Join(b.ndkRoot, "toolchains")} {
			if !exists(p) {
				return fail("--fdroid: нет %s (нужны build-tools %s, %s, NDK %s)", p, bt.Version, plat.Version, ndk.Version)
			}
		}
		return nil
	}
	if err := b.ensureJDK(); err != nil {
		return err
	}
	sdk := filepath.Join(b.Tools, "android-sdk")
	sm := filepath.Join(sdk, "cmdline-tools", "latest", "bin", bat("sdkmanager"))
	if !exists(sm) {
		f, err := b.fetch(cmdlineToolsLockName())
		if err != nil {
			return err
		}
		dst := filepath.Join(sdk, "cmdline-tools", "latest")
		os.RemoveAll(dst)
		if err := extract(f, dst, 1); err != nil {
			return fail("не удалось распаковать cmdline-tools: %v", err)
		}
	}
	env := append(b.javaEnv(), "ANDROID_USER_HOME="+filepath.Join(b.Tools, "android-user-home"), "ANDROID_PREFS_ROOT="+filepath.Join(b.Tools, "android-user-home"))
	b.btDir = filepath.Join(sdk, "build-tools", bt.Version)
	b.ndkRoot = filepath.Join(sdk, "ndk", ndk.Version)
	ready := exists(filepath.Join(b.btDir, exe("aapt2"))) && exists(filepath.Join(sdk, "platforms", plat.Version, "android.jar")) && exists(filepath.Join(b.ndkRoot, "toolchains"))
	if !ready {
		if !exists(filepath.Join(sdk, "licenses", "android-sdk-license")) {
			switch {
			case isTerminal(os.Stdin):
				logf("Нужно согласие с лицензиями Android SDK. sdkmanager покажет тексты; сборка APK продолжится только при ответе «y».")
				runInteractive(env, sm, "--sdk_root="+sdk, "--licenses")
			case b.O.AcceptLicenses:
				logf("Лицензии Android SDK приняты параметром --accept-android-licenses")
				runWithInput(env, strings.Repeat("y\n", 50), sm, "--sdk_root="+sdk, "--licenses")
			default:
				return fail("требуется согласие с лицензиями Android SDK. Запустите в терминале или добавьте --accept-android-licenses, если вы их прочитали и принимаете.")
			}
			if !exists(filepath.Join(sdk, "licenses", "android-sdk-license")) {
				return fail("лицензии Android SDK не приняты — APK не собирается")
			}
		}
		// sdkmanager сам проверяет контрольные суммы пакетов по подписанному манифесту Google.
		logf("Устанавливаю build-tools;%s, platforms;%s, ndk;%s в .tools/android-sdk", bt.Version, plat.Version, ndk.Version)
		if err := run(cmdOpt{env: env}, sm, "--sdk_root="+sdk, "--install", "build-tools;"+bt.Version, "platforms;"+plat.Version, "ndk;"+ndk.Version); err != nil {
			return fail("sdkmanager не смог установить пакеты Android SDK")
		}
	}
	b.sdk = sdk
	return nil
}

func firstEnv(names ...string) string {
	for _, n := range names {
		if v := os.Getenv(n); v != "" {
			return v
		}
	}
	return ""
}

func (b *Build) androidEnv() []string {
	return append(b.javaEnv(), "ANDROID_HOME="+b.sdk, "ANDROID_SDK_ROOT="+b.sdk, "ANDROID_NDK_ROOT="+b.ndkRoot, "ANDROID_NDK_HOME="+b.ndkRoot)
}

// ---------------------------------------------------------------- контейнер для Linux

// containerEngine — podman или docker (FP_CONTAINER выбирает явно).
func containerEngine() string {
	if e := os.Getenv("FP_CONTAINER"); e != "" {
		return e
	}
	for _, e := range []string{"podman", "docker"} {
		if lookPath(e) {
			return e
		}
	}
	return ""
}

// nativeLinux — Linux-сборка прямо на этой машине (та же ОС и архитектура).
func nativeLinux(t Target) bool { return runtime.GOOS == "linux" && t.Arch == runtime.GOARCH }

// containerFor — движок контейнеров для сборки Linux не на «своей» машине.
func (b *Build) containerFor(t Target) string {
	if nativeLinux(t) {
		return ""
	}
	return containerEngine()
}

// containerImage — закреплённый образ Debian (по digest после --pin).
func (b *Build) containerImage(engine string) (string, error) {
	e, err := b.lock.must("linux-build-image")
	if err != nil {
		return "", err
	}
	if e.SHA != "" {
		return strings.SplitN(e.Version, ":", 2)[0] + "@" + e.SHA, nil
	}
	if !b.O.Pin {
		return "", fail("образ %s не закреплён по digest. Выполните: ./build.sh --pin", e.Version)
	}
	if err := run(cmdOpt{}, engine, "pull", e.Version); err != nil {
		return "", err
	}
	d, err := output(cmdOpt{}, engine, "image", "inspect", "--format", "{{index .RepoDigests 0}}", e.Version)
	if err != nil || !strings.Contains(d, "@sha256:") {
		return "", fail("не удалось узнать digest образа %s", e.Version)
	}
	digest := d[strings.Index(d, "@")+1:]
	b.lock.set("linux-build-image", 3, digest)
	logf("Закреплено: образ %s@%s", e.Version, digest)
	return strings.SplitN(e.Version, ":", 2)[0] + "@" + digest, nil
}
