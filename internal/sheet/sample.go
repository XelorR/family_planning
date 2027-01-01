package sheet

import "familyplanner/internal/model"

// Sample is a demo day for tests and print checks. The data is deliberately Russian.
func Sample(date string, people int) (model.Day, model.Family) {
	fam := model.DefaultFamily()
	fam.People[2].Name = "Костя"
	fam.People[3].Name = "Аня"
	all := []model.PersonID{"papa", "mama", "son", "daughter"}
	d := model.Day{Schema: model.SchemaVersion, Date: date, People: all[:people]}
	ev := func(id, title string, s, e int, icon string, ps ...model.PersonID) *model.Event {
		d.Events = append(d.Events, model.Event{ID: id, Title: title, Start: s, End: e, People: ps, Icon: icon})
		return &d.Events[len(d.Events)-1]
	}
	h := func(hh, mm int) int { return hh*60 + mm }
	ev("e1", "Завтрак", h(7, 0), h(7, 30), "food", "papa", "mama", "son", "daughter")
	x := ev("e2", "Отвезти в школу", h(7, 45), h(8, 15), "car", "papa", "son")
	x.Help = &model.Help{From: "papa", To: "son"}
	ev("e3", "Работа", h(9, 0), h(13, 0), "work", "papa")
	ev("e4", "Созвон с банком", h(11, 0), h(11, 30), "", "papa") // overlaps e3
	ev("e5", "Школа", h(8, 30), h(13, 30), "school", "son")
	ev("e6", "Таблетка", h(13, 30), h(13, 45), "doctor", "mama") // 15 minutes: footnote
	x = ev("e7", "Музыкальная школа: сольфеджио и хор", h(16, 0), h(17, 30), "music", "son")
	x.TravelBefore, x.TravelAfter = 20, 20
	x.Note = "взять ноты и сменку"
	ev("e8", "Прогулка в парке", h(18, 0), h(19, 0), "walk", "papa", "daughter") // non-adjacent with 4 columns
	ev("e9", "Ужин", h(19, 0), h(19, 45), "food", "papa", "mama", "son", "daughter")
	ev("e10", "Сон", h(20, 30), h(21, 0), "sleep", "son", "daughter")
	ev("e11", "Почитать вслух перед сном и обсудить прочитанное", h(20, 0), h(20, 30), "", "mama", "daughter")
	ev("e12", "Встать", h(6, 30), h(6, 45), "", "papa") // before the grid start: the grid expands
	return d, fam
}
