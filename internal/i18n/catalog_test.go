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

// Ключи, которые хранятся в константах и переводятся при показе.
var constKeys = []string{
	rtsync.StateConnecting, rtsync.StateOnline, rtsync.StateOffline, rtsync.StateError, rtsync.StateStopped,
}

// Тестовые данные с русскими именами — допустимы.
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

// TestCatalog: у каждого T/F/N(«…») есть русский перевод с теми же подстановками,
// в каталоге нет мёртвых ключей, а вне i18n в строках нет кириллицы.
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
						t.Errorf("%s: ключ перевода склеен из частей — T/F увидят другую строку", fset.Position(n.Pos()))
					}
				}
			case *ast.BasicLit:
				if n.Kind == token.STRING && !cyrillicAllowed[rel] {
					if s, _ := strconv.Unquote(n.Value); hasCyrillic(s) {
						t.Errorf("%s: кириллица в строке вне каталога: %s", fset.Position(n.Pos()), n.Value)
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
			t.Errorf("нет перевода (%s): %q", where, k)
			continue
		}
		if verbs(k) != verbs(v) {
			t.Errorf("подстановки не совпадают: %q → %q", k, v)
		}
	}
	for k := range ru {
		if _, ok := used[k]; !ok {
			t.Errorf("лишний ключ в каталоге: %q", k)
		}
	}
	if len(used) < 100 {
		t.Errorf("найдено подозрительно мало ключей: %d", len(used))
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
	for tag, want := range map[string]i18n.Lang{"ru_RU.UTF-8": i18n.RU, "ru-RU": i18n.RU, "ru": i18n.RU, "en_US": i18n.EN, "de-DE": i18n.EN, "": i18n.EN} {
		if got := i18n.Parse(tag); got != want {
			t.Errorf("Parse(%q) = %q, want %q", tag, got, want)
		}
	}
	i18n.SetSystemLocale("ru-RU")
	if i18n.Set(i18n.Auto) != i18n.RU {
		t.Error("Auto с системным ru-RU должен дать RU")
	}
	i18n.SetSystemLocale("en-GB")
	if i18n.Set(i18n.Auto) != i18n.EN {
		t.Error("Auto с системным en-GB должен дать EN")
	}
}
