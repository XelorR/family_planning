package planner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"familyplanner/internal/grid"
	"familyplanner/internal/model"
	"familyplanner/internal/store"
)

func open(t *testing.T, root, date string) *Planner {
	t.Helper()
	st, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	p := New(st, date)
	t.Cleanup(p.Close)
	return p
}

func readDay(t *testing.T, root, date string) model.Day {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "days", date+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var d model.Day
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// Критерий: рамкой от Папы 7:00 до соседней колонки 8:00 создаётся ОДНО общее событие.
func TestAcceptanceFrameCreatesOneSharedEvent(t *testing.T) {
	root := t.TempDir()
	p := open(t, root, "2026-12-31")
	cols := p.Columns()
	l := grid.Layout{Cols: cols, Start: 420, End: 1260, Step: 15, SlotPx: 20, ColPx: 100}
	a := l.CellAt(10, 1)                     // Папа, 7:00
	b := l.CellAt(1*100+50, l.TimePx(480)-1) // соседняя колонка, слот 7:45
	s, e, c0, c1 := grid.FrameSpan(a, b, l.Step)
	if _, err := p.CreateEvent("Завтрак", s, e, cols[c0:c1+1]); err != nil {
		t.Fatal(err)
	}
	p.Flush()
	d := readDay(t, root, "2026-12-31")
	if len(d.Events) != 1 {
		t.Fatalf("событий %d", len(d.Events))
	}
	ev := d.Events[0]
	if ev.Start != 420 || ev.End != 480 || !reflect.DeepEqual(ev.People, []model.PersonID{"papa", "mama"}) {
		t.Fatalf("%+v", ev)
	}
}

// Критерий: день на двоих, затем следующий на четверых — ничего не потеряно.
func TestAcceptanceTwoThenFour(t *testing.T) {
	root := t.TempDir()
	p := open(t, root, "2027-01-01")
	if _, err := p.CreateEvent("Работа", 540, 1080, []model.PersonID{"mama"}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.CreateEvent("Школа", 480, 780, []model.PersonID{"son", "daughter"}); err != nil {
		t.Fatal(err)
	}
	// день на двоих: дети уехали
	_ = p.SetPresent("son", false)
	_ = p.SetPresent("daughter", false)
	if _, err := p.CreateEvent("Кино", 1140, 1260, []model.PersonID{"papa", "mama"}); err != nil {
		t.Fatal(err)
	}
	if got := p.Columns(); !reflect.DeepEqual(got, []model.PersonID{"papa", "mama"}) {
		t.Fatalf("колонки %v", got)
	}
	// следующий день — на четверых
	p.Open("2027-01-02")
	if len(p.Columns()) != 4 {
		t.Fatalf("новый день: %v", p.Columns())
	}
	_, _ = p.CreateEvent("Каток", 600, 720, []model.PersonID{"papa", "mama", "son", "daughter"})
	p.Flush()
	// перезапуск
	p2 := open(t, root, "2027-01-01")
	if len(p2.Day.Events) != 3 || len(p2.Columns()) != 2 {
		t.Fatalf("день 1 после перезапуска: %d событий, колонки %v", len(p2.Day.Events), p2.Columns())
	}
	_ = p2.SetPresent("son", true)
	_ = p2.SetPresent("daughter", true)
	if len(p2.Columns()) != 4 || len(grid.Parts(p2.Day, p2.Columns())) != 3 {
		t.Fatal("события детей не вернулись")
	}
	p2.Open("2027-01-02")
	if len(p2.Day.Events) != 1 || len(p2.Day.Events[0].People) != 4 {
		t.Fatalf("день 2: %+v", p2.Day.Events)
	}
}

func TestUndoRedoSingleStepPerAction(t *testing.T) {
	p := open(t, t.TempDir(), "2026-12-31")
	id, _ := p.CreateEvent("A", 480, 540, []model.PersonID{"papa"})
	ev := p.Day.Events[0]
	moved := grid.Move(ev, p.Columns(), 1, 60)
	_ = p.UpdateEvent(moved)
	_ = p.UpdateEvent(moved) // без изменений — не создаёт пункт отмены
	_ = p.MoveColumn(0, 3)
	if !p.Undo() || !reflect.DeepEqual(p.Columns(), []model.PersonID{"papa", "mama", "son", "daughter"}) {
		t.Fatal("undo колонок")
	}
	if !p.Undo() || p.Day.Events[0].Start != 480 {
		t.Fatal("undo перемещения")
	}
	if !p.Undo() || len(p.Day.Events) != 0 || p.CanUndo() {
		t.Fatal("undo создания")
	}
	if !p.Redo() || p.Day.Events[0].ID != id || !p.Redo() || p.Day.Events[0].Start != 540 {
		t.Fatal("redo")
	}
	_ = p.DeleteEvent(id)
	if p.CanRedo() {
		t.Fatal("новая правка должна очищать redo")
	}
}

func TestPeopleAddRenameArchive(t *testing.T) {
	root := t.TempDir()
	p := open(t, root, "2026-12-31")
	id, err := p.AddPerson("Костя")
	if err != nil || !p.Day.Present(id) {
		t.Fatal(err)
	}
	_ = p.RenamePerson("son", "Костя-старший")
	_ = p.ArchivePerson("daughter", true)
	p.Flush()
	p2 := open(t, root, "2027-01-05")
	if p2.Family.Name("son") != "Костя-старший" || p2.Day.Present("daughter") || !p2.Day.Present(id) {
		t.Fatalf("%+v / %v", p2.Family, p2.Day.People)
	}
	if p2.Undo() {
		t.Fatal("история не должна переходить между запусками")
	}
}

func TestBrokenDayIsNotOverwritten(t *testing.T) {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "days"), 0o755)
	bad := []byte(`{"schema":1,"date":"2026-12-31","events":[{"id":`)
	_ = os.WriteFile(filepath.Join(root, "days", "2026-12-31.json"), bad, 0o644)
	p := open(t, root, "2026-12-31")
	if p.ReadOnly == "" {
		t.Fatal("ожидался режим только чтения")
	}
	if _, err := p.CreateEvent("X", 480, 540, []model.PersonID{"papa"}); err == nil {
		t.Fatal("правка повреждённого дня должна отклоняться")
	}
	p.Flush()
	if b, _ := os.ReadFile(filepath.Join(root, "days", "2026-12-31.json")); string(b) != string(bad) {
		t.Fatal("повреждённый файл перезаписан")
	}
	p.Open("2027-01-01") // другие дни работают
	if _, err := p.CreateEvent("X", 480, 540, []model.PersonID{"papa"}); err != nil {
		t.Fatal(err)
	}
}

func TestBrokenPeopleBlocksOnlyPeopleEdits(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "people.json"), []byte("{oops"), 0o644)
	p := open(t, root, "2026-12-31")
	if _, err := p.AddPerson("Костя"); err == nil {
		t.Fatal("правка участников при повреждённом people.json должна отклоняться")
	}
	if _, err := p.CreateEvent("X", 480, 540, []model.PersonID{"papa"}); err != nil {
		t.Fatal(err)
	}
	p.Flush()
	if b, _ := os.ReadFile(filepath.Join(root, "people.json")); string(b) != "{oops" {
		t.Fatal("people.json перезаписан")
	}
}

func TestExternalChangeReloadsButOwnWriteIgnored(t *testing.T) {
	root := t.TempDir()
	p := open(t, root, "2026-12-31")
	_, _ = p.CreateEvent("Своё", 480, 540, []model.PersonID{"papa"})
	p.Flush()
	if p.External([]string{DayFile("2026-12-31")}) {
		t.Fatal("собственная запись принята за внешнюю")
	}
	// «Syncthing» привёз новую версию дня
	d := readDay(t, root, "2026-12-31")
	d.Events = append(d.Events, model.Event{ID: "ext", Title: "С телефона", Start: 600, End: 660, People: []model.PersonID{"mama"}})
	b, _ := json.Marshal(d)
	_ = store.WriteFileAtomic(filepath.Join(root, "days", "2026-12-31.json"), b)
	if !p.External([]string{DayFile("2026-12-31"), DayFile("2027-01-01")}) || len(p.Day.Events) != 2 {
		t.Fatalf("внешнее изменение не подхвачено: %+v", p.Day.Events)
	}
}

func TestMemoryModeWithoutFolder(t *testing.T) {
	p := New(nil, "2026-12-31")
	if _, err := p.CreateEvent("X", 480, 540, []model.PersonID{"papa"}); err != nil || len(p.Day.Events) != 1 {
		t.Fatal(err)
	}
	p.Flush()
	p.Close()
}

func TestFutureSchemaReadOnly(t *testing.T) {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "days"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "days", "2026-12-31.json"), []byte(`{"schema":99,"date":"2026-12-31","people":["papa"],"events":[]}`), 0o644)
	p := open(t, root, "2026-12-31")
	if p.ReadOnly == "" || p.CanUndo() {
		t.Fatal("ожидался режим только чтения")
	}
}

func TestSettingsSavedAndNormalized(t *testing.T) {
	root := t.TempDir()
	p := open(t, root, "2026-12-31")
	p.SetSettings(grid.Settings{DayStart: 6*60 + 30, DayEnd: 22 * 60, Step: 15})
	p.Flush()
	p2 := open(t, root, "2026-12-31")
	if p2.Settings.DayStart != 6*60 || p2.Settings.DayEnd != 22*60 {
		t.Fatalf("%+v", p2.Settings)
	}
}
