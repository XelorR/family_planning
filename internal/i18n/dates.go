package i18n

import (
	"fmt"
	"strings"
	"time"
)

var (
	ruWeekdays = [...]string{"воскресенье", "понедельник", "вторник", "среда", "четверг", "пятница", "суббота"}
	ruMonths   = [...]string{"января", "февраля", "марта", "апреля", "мая", "июня", "июля", "августа", "сентября", "октября", "ноября", "декабря"}
)

// HumanDate — дата для верхней панели: «31 декабря 2026, четверг» / «Thursday, December 31, 2026».
func HumanDate(t time.Time) string {
	if Current() == RU {
		return fmt.Sprintf("%d %s %d, %s", t.Day(), ruMonths[t.Month()-1], t.Year(), ruWeekdays[t.Weekday()])
	}
	return t.Format("Monday, January 2, 2006")
}

// HeaderDate — дата для заголовка печатного листа: «Четверг, 31 декабря 2026».
func HeaderDate(t time.Time) string {
	if Current() == RU {
		wd := []rune(ruWeekdays[t.Weekday()])
		return fmt.Sprintf("%s%s, %d %s %d", strings.ToUpper(string(wd[:1])), string(wd[1:]), t.Day(), ruMonths[t.Month()-1], t.Year())
	}
	return t.Format("Monday, January 2, 2006")
}
