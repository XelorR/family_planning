package i18n_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"familyplanner/internal/i18n"
	"familyplanner/internal/rtsync"
)

// Keys stored in constants and translated when shown.
var constKeys = []string{
	rtsync.StateConnecting, rtsync.StateOnline, rtsync.StateOffline, rtsync.StateError, rtsync.StateStopped,
}

// Sample data with Russian names is allowed.
var cyrillicAllowed = map[string]bool{"internal/sheet/sample.go": true}

func hasCyrillic(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Cyrillic, r) {
			return true
		}
	}
	return false
}

var verbRe = regexp.MustCompile(`%[-+# 0]*[0-9]*(?:\.[0-9]+)?[a-zA-Z%]`)

func verbs(s string) string { return strings.Join(verbRe.FindAllString(s, -1), " ") }

// TestCatalog: every T/F/N("…") has a Russian translation with the same verbs,
// the catalog has no dead keys, and no string outside i18n contains Cyrillic.
func TestCatalog(t *testing.T) {
	root := "../.."
	used := map[string]string{}
	for _, k := range constKeys {
		used[k] = "rtsync const"
	}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == "." {
				return nil
			}
			if rel == "internal/i18n" || strings.HasPrefix(d.Name(), ".") || d.Name() == "android" || d.Name() == "dist" || rel == "tools" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				name := ""
				switch fn := n.Fun.(type) {
				case *ast.Ident:
					name = fn.Name
				case *ast.SelectorExpr:
					if x, ok := fn.X.(*ast.Ident); ok && x.Name == "i18n" {
						name = fn.Sel.Name
					}
				}
				if (name == "T" || name == "F" || name == "N") && len(n.Args) > 0 {
					if lit, ok := n.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
						s, _ := strconv.Unquote(lit.Value)
						used[s] = rel
					} else if _, ok := n.Args[0].(*ast.BinaryExpr); ok {
						t.Errorf("%s: translation key is concatenated — T/F would see a different string", fset.Position(n.Pos()))
					}
				}
			case *ast.BasicLit:
				if n.Kind == token.STRING && !cyrillicAllowed[rel] {
					if s, _ := strconv.Unquote(n.Value); hasCyrillic(s) {
						t.Errorf("%s: Cyrillic in a string outside the catalog: %s", fset.Position(n.Pos()), n.Value)
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ru := i18n.RuCatalog()
	for k, where := range used {
		v, ok := ru[k]
		if !ok {
			t.Errorf("missing translation (%s): %q", where, k)
			continue
		}
		if verbs(k) != verbs(v) {
			t.Errorf("format verbs differ: %q → %q", k, v)
		}
	}
	for k := range ru {
		if _, ok := used[k]; !ok {
			t.Errorf("unused key in catalog: %q", k)
		}
	}
	if len(used) < 100 {
		t.Errorf("suspiciously few keys found: %d", len(used))
	}
}

func TestSwitch(t *testing.T) {
	defer i18n.Set(i18n.EN)
	i18n.Set(i18n.RU)
	if got := i18n.T("Today"); got != "Сегодня" {
		t.Fatalf("RU: %q", got)
	}
	if got := i18n.F("not sent yet: %d", 3); got != "ещё не отправлено: 3" {
		t.Fatalf("RU F: %q", got)
	}
	i18n.Set(i18n.EN)
	if got := i18n.T("Today"); got != "Today" {
		t.Fatalf("EN: %q", got)
	}
	for tag, want := range map[string]i18n.Lang{
		"ru_RU.UTF-8": i18n.RU, "ru-RU": i18n.RU, "ru": i18n.RU, "RU_ru": i18n.RU, " ru@cyrillic ": i18n.RU,
		"en_US": i18n.EN, "en": i18n.EN, "de-DE": i18n.EN, "": i18n.EN,
		// languages without a translation fall back to English
		"es-ES": i18n.EN, "es_MX.UTF-8": i18n.EN, "vi-VN": i18n.EN, "vi_VN.UTF-8": i18n.EN,
		"zh-Hans-CN": i18n.EN, "uk_UA.UTF-8": i18n.EN, "C": i18n.EN, "C.UTF-8": i18n.EN, "POSIX": i18n.EN,
	} {
		if got := i18n.Parse(tag); got != want {
			t.Errorf("Parse(%q) = %q, want %q", tag, got, want)
		}
	}
	i18n.SetSystemLocale("ru-RU")
	if i18n.Set(i18n.Auto) != i18n.RU {
		t.Error("Auto with system ru-RU must give RU")
	}
	i18n.SetSystemLocale("en-GB")
	if i18n.Set(i18n.Auto) != i18n.EN {
		t.Error("Auto with system en-GB must give EN")
	}
}

// TestFallback: a system language other than Russian or English gives English, is
// reported as unsupported, and an unknown value in config.json behaves like Auto.
func TestFallback(t *testing.T) {
	defer i18n.SetSystemLocale("")
	defer i18n.Set(i18n.EN)
	// The override is consulted first, so LANG=ru below must not win over it.
	t.Setenv("LANG", "ru_RU.UTF-8")
	for _, tag := range []string{"es-ES", "vi-VN", "vi_VN.UTF-8", "pt-BR", "ja"} {
		i18n.SetSystemLocale(tag)
		if got := i18n.Set(i18n.Auto); got != i18n.EN {
			t.Errorf("Auto with system %s = %q, want EN", tag, got)
		}
		if i18n.SystemSupported() {
			t.Errorf("%s must be reported as unsupported", tag)
		}
		if i18n.SystemTag() != tag {
			t.Errorf("SystemTag() = %q, want %q", i18n.SystemTag(), tag)
		}
		if got := i18n.Set(i18n.Lang("es")); got != i18n.EN {
			t.Errorf("unknown configured language with system %s = %q, want EN", tag, got)
		}
		if got := i18n.Set(i18n.RU); got != i18n.RU {
			t.Errorf("an explicit choice must win over the system language: %q", got)
		}
	}
	for _, tag := range []string{"ru-RU", "en-US"} {
		i18n.SetSystemLocale(tag)
		if !i18n.SystemSupported() {
			t.Errorf("%s must be supported", tag)
		}
	}
	i18n.SetSystemLocale("ru-RU")
	if i18n.Set(i18n.Lang("es")) != i18n.RU {
		t.Error("an unknown configured language must behave like Auto")
	}
}

// TestEnglishComments: the repository is English-only. Russian is allowed in the
// translation catalog values and in string literals of tests and sample data, but
// never in comments of any Go file (including ru.go and the build tool).
func TestEnglishComments(t *testing.T) {
	root := "../.."
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); path != root && (strings.HasPrefix(n, ".") || n == "dist" || n == "build") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		for _, cg := range f.Comments {
			for _, c := range cg.List {
				if hasCyrillic(c.Text) {
					t.Errorf("%s: Cyrillic in a comment: %s", fset.Position(c.Pos()), c.Text)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
