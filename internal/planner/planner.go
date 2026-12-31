// Package planner — состояние приложения: участники, текущий день, отмена/повтор,
// чтение и запись файлов папки данных. Вызывается только из потока интерфейса;
// запись на диск идёт в фоне и не блокирует интерфейс.
package planner

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"familyplanner/internal/grid"
	"familyplanner/internal/model"
	"familyplanner/internal/store"
)

const (
	peopleFile   = "people.json"
	settingsFile = "settings.json"
	historyLimit = 200
)

func DayFile(date string) string { return "days/" + date + ".json" }

// Planner — всё, что видит и меняет интерфейс.
type Planner struct {
	Family   model.Family
	Day      model.Day
	Settings grid.Settings

	// ReadOnly — причина, по которой текущий день нельзя менять (повреждённый файл,
	// файл новой версии программы). Пустая строка — можно.
	ReadOnly string
	// Notice — последнее сообщение для пользователя (ошибки чтения и т. п.).
	Notice string
	// familyRO — причина, по которой список участников нельзя менять (повреждён people.json).
	familyRO string

	st      *store.Store
	saver   *saver
	undo    []snapshot
	redo    []snapshot
	written map[string][]byte // что мы сами записали последним — чтобы не принимать своё за внешнее
	dayOK   bool              // день загружен из файла или создан нами (можно писать)
	now     func() time.Time
}

type snapshot struct {
	family model.Family
	day    model.Day
}

// New создаёт планировщик. st == nil — работа в памяти (папка ещё не выбрана).
func New(st *store.Store, date string) *Planner {
	p := &Planner{st: st, written: map[string][]byte{}, now: time.Now}
	if st != nil {
		p.saver = newSaver(st)
	}
	p.loadFamily()
	p.loadSettings()
	p.Open(date)
	return p
}

// Close дожидается окончания фоновой записи.
func (p *Planner) Close() {
	if p.saver != nil {
		p.saver.close()
	}
}

func (p *Planner) Store() *store.Store { return p.st }

// SaveError возвращает и сбрасывает последнюю ошибку фоновой записи.
func (p *Planner) SaveError() string {
	if p.saver == nil {
		return ""
	}
	return p.saver.takeError()
}

// ---------------------------------------------------------------- загрузка

func (p *Planner) read(rel string, v any) (found bool, err error) {
	if p.st == nil {
		return false, nil
	}
	b, ok, err := p.st.Read(rel)
	if err != nil || !ok {
		return ok, err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return true, fmt.Errorf("файл %s повреждён: %w", rel, err)
	}
	return true, nil
}

func (p *Planner) loadFamily() {
	var f model.Family
	found, err := p.read(peopleFile, &f)
	switch {
	case err != nil:
		p.familyRO = err.Error() + ". Список участников показан по умолчанию, файл не перезаписывается."
		p.Notice = p.familyRO
		p.Family = model.DefaultFamily()
	case !found || len(f.People) == 0:
		p.familyRO = ""
		p.Family = model.DefaultFamily()
	default:
		p.familyRO = ""
		p.Family = f
	}
}

func (p *Planner) loadSettings() {
	s := grid.DefaultSettings()
	if _, err := p.read(settingsFile, &s); err != nil {
		p.Notice = err.Error()
		s = grid.DefaultSettings()
	}
	p.Settings = s.Normalize()
}

// Open переключает на день date. История отмены относится к одному дню.
func (p *Planner) Open(date string) {
	p.undo, p.redo = nil, nil
	p.ReadOnly = ""
	var d model.Day
	found, err := p.read(DayFile(date), &d)
	switch {
	case err != nil:
		p.ReadOnly = err.Error() + ". Изменения этого дня не сохраняются, файл не перезаписан."
		p.Day = model.NewDay(date, p.Family)
	case found && d.Schema > model.SchemaVersion:
		p.ReadOnly = fmt.Sprintf("День сохранён более новой версией программы (схема %d). Обновите программу.", d.Schema)
		p.Day = d
	case found:
		if d.Events == nil {
			d.Events = []model.Event{}
		}
		d.Date = date
		p.Day = d
	default:
		p.Day = model.NewDay(date, p.Family)
	}
}

// Columns — присутствующие участники в порядке колонок (только известные).
func (p *Planner) Columns() []model.PersonID {
	var out []model.PersonID
	for _, id := range p.Day.People {
		if _, ok := p.Family.Find(id); ok {
			out = append(out, id)
		}
	}
	return out
}

// ---------------------------------------------------------------- изменения

var ErrReadOnly = errors.New("день открыт только для чтения")

// change — общий путь любой правки: снимок для отмены, правка, сохранение.
func (p *Planner) change(familyToo bool, fn func()) error {
	if p.ReadOnly != "" {
		return ErrReadOnly
	}
	if familyToo && p.familyRO != "" {
		return errors.New(p.familyRO)
	}
	p.undo = append(p.undo, snapshot{p.Family.Clone(), p.Day.Clone()})
	if len(p.undo) > historyLimit {
		p.undo = p.undo[len(p.undo)-historyLimit:]
	}
	p.redo = nil
	fn()
	p.saveDay()
	if familyToo {
		p.saveFamily()
	}
	return nil
}

func (p *Planner) CanUndo() bool { return len(p.undo) > 0 && p.ReadOnly == "" }
func (p *Planner) CanRedo() bool { return len(p.redo) > 0 && p.ReadOnly == "" }

func (p *Planner) Undo() bool { return p.step(&p.undo, &p.redo) }
func (p *Planner) Redo() bool { return p.step(&p.redo, &p.undo) }

func (p *Planner) step(from, to *[]snapshot) bool {
	if len(*from) == 0 || p.ReadOnly != "" {
		return false
	}
	s := (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]
	*to = append(*to, snapshot{p.Family.Clone(), p.Day.Clone()})
	familyChanged := !sameJSON(s.family, p.Family)
	if familyChanged && p.familyRO != "" {
		*from = append(*from, s)
		*to = (*to)[:len(*to)-1]
		return false
	}
	p.Family, p.Day = s.family, s.day
	p.saveDay()
	if familyChanged {
		p.saveFamily()
	}
	return true
}

func (p *Planner) newID(prefix string) string { return model.NewID(prefix, p.now(), rand.Uint32()) }

// CreateEvent добавляет событие и возвращает его ID.
func (p *Planner) CreateEvent(title string, start, end int, people []model.PersonID) (string, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return "", errors.New("пустое название")
	}
	if end <= start || len(people) == 0 {
		return "", errors.New("пустое событие")
	}
	id := p.newID("e")
	err := p.change(false, func() {
		p.Day.Events = append(p.Day.Events, model.Event{ID: id, Title: title, Start: start, End: end,
			People: append([]model.PersonID(nil), people...)})
	})
	return id, err
}

// UpdateEvent заменяет событие с тем же ID (результат перетаскивания или правки).
func (p *Planner) UpdateEvent(e model.Event) error {
	i := p.Day.EventIndex(e.ID)
	if i < 0 {
		return errors.New("событие не найдено")
	}
	if sameJSON(p.Day.Events[i], e) {
		return nil // без лишней записи и пункта отмены
	}
	return p.change(false, func() { p.Day.Events[i] = e.Clone() })
}

func (p *Planner) DeleteEvent(id string) error {
	i := p.Day.EventIndex(id)
	if i < 0 {
		return nil
	}
	return p.change(false, func() { p.Day.Events = append(p.Day.Events[:i], p.Day.Events[i+1:]...) })
}

// SetPresent включает или исключает участника из дня. События не удаляются:
// у отсутствующего они просто скрыты и не печатаются.
func (p *Planner) SetPresent(id model.PersonID, on bool) error {
	if p.Day.Present(id) == on {
		return nil
	}
	return p.change(false, func() {
		if on {
			p.Day.People = append(p.Day.People, id)
			return
		}
		out := p.Day.People[:0:0]
		for _, q := range p.Day.People {
			if q != id {
				out = append(out, q)
			}
		}
		p.Day.People = out
	})
}

// MoveColumn переставляет колонку (порядок сохраняется для дня).
func (p *Planner) MoveColumn(from, to int) error {
	cols := p.Columns()
	if from == to || from < 0 || from >= len(cols) {
		return nil
	}
	next := grid.Reorder(cols, from, to)
	return p.change(false, func() {
		// неизвестные участники (если есть в файле) сохраняются в конце
		known := map[model.PersonID]bool{}
		for _, c := range next {
			known[c] = true
		}
		for _, q := range p.Day.People {
			if !known[q] {
				next = append(next, q)
			}
		}
		p.Day.People = next
	})
}

func (p *Planner) AddPerson(name string) (model.PersonID, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("пустое имя")
	}
	id := model.PersonID(p.newID("p"))
	err := p.change(true, func() {
		p.Family.People = append(p.Family.People, model.Person{ID: id, Name: name})
		p.Day.People = append(p.Day.People, id)
	})
	return id, err
}

func (p *Planner) RenamePerson(id model.PersonID, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("пустое имя")
	}
	return p.changePerson(id, func(q *model.Person) { q.Name = name })
}

// ArchivePerson скрывает участника из новых дней и списков; его события и дни не трогаются.
func (p *Planner) ArchivePerson(id model.PersonID, archived bool) error {
	return p.changePerson(id, func(q *model.Person) { q.Archived = archived })
}

func (p *Planner) changePerson(id model.PersonID, fn func(*model.Person)) error {
	for i := range p.Family.People {
		if p.Family.People[i].ID == id {
			next := p.Family.People[i]
			fn(&next)
			if next == p.Family.People[i] {
				return nil
			}
			return p.change(true, func() { p.Family.People[i] = next })
		}
	}
	return errors.New("участник не найден")
}

// ---------------------------------------------------------------- запись

func (p *Planner) saveDay() {
	if p.ReadOnly == "" {
		p.save(DayFile(p.Day.Date), p.Day)
	}
}

func (p *Planner) saveFamily() {
	p.Family.Schema = model.SchemaVersion
	p.save(peopleFile, p.Family)
}

func (p *Planner) save(rel string, v any) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		p.Notice = err.Error()
		return
	}
	b = append(b, '\n')
	p.written[rel] = b
	if p.saver != nil {
		p.saver.put(rel, b)
	}
}

// Flush дожидается записи всего, что поставлено в очередь (для тестов и выхода).
func (p *Planner) Flush() {
	if p.saver != nil {
		p.saver.flush()
	}
}

// ---------------------------------------------------------------- внешние изменения

// External обрабатывает пути, изменившиеся в папке (из опроса store.Scan/Diff).
// Возвращает true, если видимое состояние изменилось.
func (p *Planner) External(paths []string) bool {
	if p.st == nil {
		return false
	}
	changed := false
	for _, rel := range paths {
		switch rel {
		case DayFile(p.Day.Date):
			if p.isOwnWrite(rel) {
				continue
			}
			p.Open(p.Day.Date)
			changed = true
		case peopleFile:
			if p.isOwnWrite(rel) {
				continue
			}
			p.loadFamily()
			changed = true
		case settingsFile:
			p.loadSettings()
			changed = true
		}
	}
	return changed
}

func (p *Planner) isOwnWrite(rel string) bool {
	if p.saver != nil && p.saver.pending(rel) {
		return true // наша запись ещё в пути — её результат и увидим
	}
	b, ok, err := p.st.Read(rel)
	return err == nil && ok && bytes.Equal(b, p.written[rel])
}

func sameJSON(a, b any) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return bytes.Equal(ja, jb)
}

// ---------------------------------------------------------------- фоновая запись

// saver пишет последнюю версию каждого файла в фоне; частые правки схлопываются.
type saver struct {
	st      *store.Store
	lastErr string
	mu      sync.Mutex
	cond    *sync.Cond
	queue   map[string][]byte
	busy    map[string]bool
	closing bool
	done    chan struct{}
}

func newSaver(st *store.Store) *saver {
	s := &saver{st: st, queue: map[string][]byte{}, busy: map[string]bool{}, done: make(chan struct{})}
	s.cond = sync.NewCond(&s.mu)
	go s.loop()
	return s
}

func (s *saver) put(rel string, b []byte) {
	s.mu.Lock()
	s.queue[rel] = b
	s.mu.Unlock()
	s.cond.Broadcast()
}

func (s *saver) pending(rel string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, q := s.queue[rel]
	return q || s.busy[rel]
}

func (s *saver) loop() {
	defer close(s.done)
	s.mu.Lock()
	for {
		for len(s.queue) == 0 && !s.closing {
			s.cond.Wait()
		}
		if len(s.queue) == 0 && s.closing {
			s.mu.Unlock()
			return
		}
		var rel string
		var b []byte
		for rel, b = range s.queue {
			break
		}
		delete(s.queue, rel)
		s.busy[rel] = true
		s.mu.Unlock()
		err := s.st.Write(rel, b)
		s.mu.Lock()
		delete(s.busy, rel)
		if err != nil {
			s.lastErr = fmt.Sprintf("Не удалось сохранить %s: %v", rel, err)
		}
		s.cond.Broadcast()
	}
}

func (s *saver) takeError() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.lastErr
	s.lastErr = ""
	return e
}

func (s *saver) flush() {
	s.mu.Lock()
	for len(s.queue) > 0 || len(s.busy) > 0 {
		s.cond.Wait()
	}
	s.mu.Unlock()
}

func (s *saver) close() {
	s.mu.Lock()
	s.closing = true
	s.mu.Unlock()
	s.cond.Broadcast()
	<-s.done
}

// SetSettings меняет диапазон сетки (общий для всех устройств, settings.json).
// Это настройка, а не правка дня, поэтому в историю отмены не попадает.
func (p *Planner) SetSettings(s grid.Settings) {
	s = s.Normalize()
	if s == p.Settings {
		return
	}
	p.Settings = s
	p.save(settingsFile, s)
}
