// Package i18n — языки интерфейса: английский и русский.
//
// Ключ сообщения — английский текст; русский перевод лежит в каталоге ru.go.
// Так код читается без таблиц идентификаторов, а тест TestCatalog проверяет,
// что у каждого T("…") и F("…") в программе есть перевод и что в коде вне
// этого пакета не осталось кириллицы в строках.
package i18n

import (
	"fmt"
	"strings"
	"sync/atomic"
)

// Названия языков — на самих языках, не переводятся.
const (
	NameEN = "English"
	NameRU = "Русский"
)

// Lang — язык интерфейса. Auto — как в системе.
type Lang string

const (
	Auto Lang = ""
	EN   Lang = "en"
	RU   Lang = "ru"
)

var cur atomic.Value // Lang

func init() { cur.Store(EN) }

// Set выбирает язык. Auto — язык системы (если он не русский — английский).
func Set(l Lang) Lang {
	if l != EN && l != RU {
		l = Detect()
	}
	cur.Store(l)
	return l
}

// Current — действующий язык (никогда не Auto).
func Current() Lang { return cur.Load().(Lang) }

// T переводит сообщение на текущий язык. Неизвестный ключ возвращается как есть.
func T(msg string) string {
	if Current() == RU {
		if s, ok := ru[msg]; ok {
			return s
		}
	}
	return msg
}

// N помечает строку как ключ перевода, не переводя её сейчас: для текстов
// ошибок и состояний, которые создаются заранее, а переводятся при показе через T.
// Тест каталога находит такие ключи так же, как T("…").
func N(msg string) string { return msg }

// F — T с подстановкой аргументов (fmt.Sprintf).
func F(format string, args ...any) string { return fmt.Sprintf(T(format), args...) }

// Parse превращает системный тег языка (ru_RU.UTF-8, ru-RU, ru) в Lang.
func Parse(tag string) Lang {
	tag = strings.ToLower(strings.TrimSpace(tag))
	if i := strings.IndexAny(tag, "_-.@"); i >= 0 {
		tag = tag[:i]
	}
	if tag == "ru" {
		return RU
	}
	return EN
}

// Detect — язык системы; при неудаче — английский.
func Detect() Lang {
	for _, t := range systemLocales() {
		if t = strings.TrimSpace(t); t != "" && t != "C" && t != "POSIX" {
			return Parse(t)
		}
	}
	return EN
}

// SetSystemLocale задаёт язык системы снаружи (Android: из Java до первого кадра).
func SetSystemLocale(tag string) { sysOverride.Store(tag) }

var sysOverride atomic.Value // string

func overrideLocale() string {
	if v, ok := sysOverride.Load().(string); ok {
		return v
	}
	return ""
}
