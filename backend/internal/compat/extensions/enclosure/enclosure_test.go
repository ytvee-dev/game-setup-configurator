package enclosure

import (
	"slices"
	"testing"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
)

func TestTrayFit(t *testing.T) {
	geometry := core.Results{"03.1": core.Pass, "03.3": core.Pass}
	board := Motherboard{
		ID: "board", Admitted: true, ModelRevision: ModelRevision{"Board", "2"},
		Format: "ATX", Layout: BackConnect, RequiredCutouts: []string{"power", "usb"},
	}
	enclosure := Case{ID: "case", Name: "Case", Admitted: true, Trays: map[string]Tray{
		"ATX":  {StandardSupport: core.Pass, BackSupport: core.Pass, Cutouts: []string{"power", "usb"}},
		"mATX": {StandardSupport: core.Pass, BackSupport: core.Conflict},
	}}
	check := func(name string, enclosure Case, board Motherboard, want core.Status, consult bool) Fit {
		t.Helper()
		got := EvaluateFit(enclosure, board, geometry)
		if got.Check.Status != want || (got.SellerQuestion != "") != consult ||
			!got.Check.Required || (got.Replacement != "") != (want == core.Conflict) {
			t.Fatalf("%s: got %+v, want %s and consultation=%v", name, got, want, consult)
		}
		return got
	}
	check("T01-1 case first", enclosure, board, core.Pass, false)
	standard := board
	standard.Layout = Standard
	check("T01-1 replace with standard", enclosure, standard, core.NotApplicable, false)
	standardOnly := Case{ID: "standard", Admitted: true, Trays: map[string]Tray{
		"ATX": {StandardSupport: core.Pass, CutoutsComplete: true},
	}}
	got := check("T01-2", standardOnly, board, core.Conflict, false)
	if !slices.Equal(got.MissingCutouts, []string{"power", "usb"}) {
		t.Fatalf("T01-2: missing cutouts = %v", got.MissingCutouts)
	}
	small := board
	small.Format = "mATX"
	check("T01-3", enclosure, small, core.Conflict, false)
	unsure := Case{ID: "unsure", Admitted: true, Trays: map[string]Tray{
		"ATX": {BackSupport: core.Pass, Cutouts: []string{"power"}, ExactBoards: map[ModelRevision]core.Status{
			{"Board", "1"}: core.Pass,
			{"Other", "2"}: core.Conflict,
		}},
	}}
	check("T01-4", unsure, board, core.Unknown, true)
	older := board
	older.Revision = "1"
	check("T01-4 documented revision", unsure, older, core.Pass, false)
	other := board
	other.Model = "Other"
	check("T01-4 excluded exact revision", unsure, other, core.Conflict, false)
	unlisted := board
	unlisted.Admitted = false
	check("no consultation for a model outside the catalog", unsure, unlisted, core.Unknown, false)
	check("T01-5 board first", Case{}, board, core.Pending, false)
	check("T01-5 add case", enclosure, board, core.Pass, false)
	check("T01-5 remove case", Case{}, board, core.Pending, false)
	check("case only", enclosure, Motherboard{}, core.Pending, false)

	geometry["03.3"] = core.Conflict
	check("base width conflict owns the diagnostic", enclosure, board, core.NotApplicable, false)
	delete(geometry, "03.3")
	check("unknown base geometry cannot pass", enclosure, board, core.Unknown, false)
	geometry["03.3"] = core.NotApplicable
	check("no format-specific width limit", enclosure, board, core.Pass, false)
}

func TestColorGroups(t *testing.T) {
	position := func(id string, group Group, colors ...string) Position {
		return Position{ID: id, Name: id, Group: group, Colors: colors, Quantity: 1}
	}
	gpu := position("GPU", System, "белый")
	casePart := position("Корпус", System, "белый", "чёрный")
	mouse := position("Мышь", Peripheral, "чёрный")
	ram := position("ОЗУ", System, "чёрный")
	build := []Position{gpu, casePart, mouse}

	check := func(name string, positions []Position, want ...Group) []ColorNotice {
		t.Helper()
		got := ColorNotices(positions)
		var groups []Group
		for _, notice := range got {
			groups = append(groups, notice.Group)
		}
		if !slices.Equal(groups, want) {
			t.Fatalf("%s: groups = %v, want %v", name, groups, want)
		}
		return got
	}
	check("T02-1", build)
	expanded := append(slices.Clone(build), ram)
	got := check("T02-2 add candidate", expanded, System)
	if len(got[0].Positions) != 3 || got[0].Positions[2].Name != ram.Name ||
		!slices.Equal(got[0].Positions[1].Colors, casePart.Colors) {
		t.Fatalf("T02-2: notice = %+v", got[0])
	}
	check("T02-2 remove candidate", build)
	check("T02-3", []Position{casePart,
		position("1", System, "белый", "серый"),
		position("2", System, "чёрный", "серый"),
	}, System)

	unknown := position("Цвет не указан", System)
	check("T02-4 normalized passport inputs", []Position{ram, position("RGB корпус", System, "чёрный"), unknown})
	repeat := ram
	repeat.ID = "ОЗУ-2"
	repeat.Quantity = 2
	got = check("unknown and repeated rows stay in the notice", append(expanded, unknown, repeat), System)
	if len(got[0].Positions) != 5 || len(got[0].Positions[3].Colors) != 0 || got[0].Positions[4].Quantity != 2 {
		t.Fatalf("notice rows = %+v", got[0].Positions)
	}

	keyboard := position("Клавиатура", Peripheral, "белый")
	twoGroups := []Position{gpu, ram, keyboard, mouse}
	got = check("T02-5 separate lists", twoGroups, System, Peripheral)
	if got[0].Positions[0].ID != gpu.ID || got[1].Positions[1].ID != mouse.ID {
		t.Fatalf("notice rows = %+v", got)
	}
	twoGroups[3].Colors = slices.Clone(keyboard.Colors)
	check("T02-5 updated mouse SKU", twoGroups, System)
}
