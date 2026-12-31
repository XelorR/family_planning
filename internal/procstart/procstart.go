// Package procstart сообщает момент старта процесса ОС — чтобы честно мерить
// холодный старт «до первого кадра», включая загрузку бинарника и рантайма Go.
package procstart

import "time"

// initTime — запасной вариант: момент инициализации пакета (чуть позже старта процесса).
var initTime = time.Now()

// Time возвращает время старта процесса и true, если оно взято у ОС.
func Time() (time.Time, bool) {
	if t, ok := osStart(); ok {
		return t, true
	}
	return initTime, false
}
