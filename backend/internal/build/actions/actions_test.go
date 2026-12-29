package actions

import (
	"errors"
	"slices"
	"strconv"
	"testing"
)

func catalog(sku string) (Selection, bool) {
	switch sku {
	case "G1":
		return Selection{Category: "gpu", Selectable: true, CanMarkOwned: true}, true
	case "R1", "R2":
		return Selection{Category: "memory", Selectable: true, CanMarkOwned: true}, true
	case "C1":
		return Selection{Category: "cpu", Selectable: true, CanMarkOwned: true}, true
	case "B1", "B2":
		return Selection{Category: "motherboard", Selectable: true, CanMarkOwned: true}, true
	case "D1":
		return Selection{Category: "storage", Selectable: true, CanMarkOwned: true}, true
	case "G-sold":
		return Selection{Category: "gpu", CanMarkOwned: true}, true
	default:
		return Selection{}, false
	}
}

func apply(t *testing.T, lines []Line, action Action, id string) []Line {
	t.Helper()
	before := slices.Clone(lines)
	result, err := Apply(lines, action, catalog, func() string { return id })
	if err != nil || !slices.Equal(lines, before) {
		t.Fatalf("%+v: result = %+v, error = %v, input = %+v", action, result, err, lines)
	}
	return result
}

func reject(t *testing.T, lines []Line, action Action, id string, want error) {
	t.Helper()
	before := slices.Clone(lines)
	result, err := Apply(lines, action, catalog, func() string { return id })
	if !errors.Is(err, want) || !slices.Equal(lines, before) || !slices.Equal(result, before) {
		t.Fatalf("%+v: want %v and unchanged lines; got %v, input %+v, result %+v", action, want, err, lines, result)
	}
}

func TestAllStarterOrdersAndRemoveWithoutCascade(t *testing.T) {
	orders := [][]string{
		{"G1", "R1", "C1"}, {"G1", "C1", "R1"},
		{"R1", "G1", "C1"}, {"R1", "C1", "G1"},
		{"C1", "G1", "R1"}, {"C1", "R1", "G1"},
	}
	for _, order := range orders {
		t.Run(order[0]+order[1]+order[2], func(t *testing.T) {
			var lines []Line
			for _, sku := range order {
				reject(t, lines, Action{Kind: Add, SKU: "B1", Quantity: 1}, "board", ErrStarterIncomplete)
				lines = apply(t, lines, Action{Kind: Add, SKU: sku, Quantity: 1}, sku)
			}
			lines = apply(t, lines, Action{Kind: Add, SKU: "B1", Quantity: 1}, "board")
			if state, slots := platformFixture(lines); state != "pass" || slots != 2 {
				t.Fatalf("completed starter = %s with %d DIMMs", state, slots)
			}

			for _, removed := range order {
				remaining := apply(t, lines, Action{Kind: Remove, LineID: removed}, "")
				want := slices.DeleteFunc(slices.Clone(lines), func(line Line) bool { return line.ID == removed })
				if !slices.Equal(remaining, want) {
					t.Fatalf("remove %s = %+v, want %+v", removed, remaining, want)
				}
				if removed == "C1" {
					if state, _ := platformFixture(remaining); state != "waiting" {
						t.Fatalf("without CPU = %s, want waiting", state)
					}
				}
				reject(t, remaining, Action{Kind: Add, SKU: "D1", Quantity: 1}, "disk", ErrStarterIncomplete)
				reject(t, remaining, Action{Kind: Replace, LineID: "board", SKU: "B2"}, "", ErrStarterIncomplete)
				restored := apply(t, remaining, Action{Kind: Add, SKU: removed, Quantity: 1}, removed)
				apply(t, restored, Action{Kind: Add, SKU: "D1", Quantity: 1}, "disk")
			}
		})
	}
}

func TestRepeatAndManualResourceConflict(t *testing.T) {
	lines := []Line{
		{ID: "gpu", SKU: "G1", Category: "gpu", Quantity: 1},
		{ID: "cpu", SKU: "C1", Category: "cpu", Quantity: 1},
		{ID: "ram-buy", SKU: "R1", Category: "memory", Quantity: 1},
		{ID: "board", SKU: "B1", Category: "motherboard", Quantity: 1},
	}
	lines = apply(t, lines, Action{Kind: Add, SKU: "R1", Quantity: 1, Owned: true}, "ram-owned")
	if lines[2].Owned || !lines[4].Owned || lines[2].SKU != lines[4].SKU || lines[2].ID == lines[4].ID {
		t.Fatalf("repeated product lost separate ownership: %+v", lines)
	}
	if state, slots := platformFixture(lines); state != "pass" || slots != 4 {
		t.Fatalf("two kits = %s with %d DIMMs", state, slots)
	}

	overCapacity := apply(t, lines, Action{Kind: SetQuantity, LineID: "ram-owned", Quantity: 2}, "")
	if state, slots := platformFixture(overCapacity); state != "conflict" || slots != 6 {
		t.Fatalf("three kits = %s with %d DIMMs", state, slots)
	}
	want := Line{ID: "ram-owned", SKU: "R2", Category: "memory", Quantity: 2, Owned: true}
	replaced := apply(t, overCapacity, Action{Kind: Replace, LineID: want.ID, SKU: want.SKU}, "")
	if replaced[4] != want || !slices.Equal(replaced[:4], lines[:4]) {
		t.Fatalf("replace changed identity, position or ownership: %+v", replaced)
	}
	reduced := apply(t, replaced, Action{Kind: SetQuantity, LineID: want.ID, Quantity: 1}, "")
	if state, slots := platformFixture(reduced); state != "pass" || slots != 4 {
		t.Fatalf("reducing quantity = %s with %d DIMMs", state, slots)
	}

	reject(t, lines, Action{Kind: Add, SKU: "C1", Quantity: 1}, "cpu-2", ErrRepeatNotAllowed)
	reject(t, lines, Action{Kind: SetQuantity, LineID: "cpu", Quantity: 2}, "", ErrRepeatNotAllowed)
	reject(t, lines, Action{Kind: Replace, LineID: "cpu", SKU: "B2"}, "", ErrInvalidCategory)
	for i := 0; i < 2; i++ {
		lines = apply(t, lines, Action{Kind: Add, SKU: "D1", Quantity: 1}, "disk-"+strconv.Itoa(i))
	}
	withoutCPU := apply(t, lines, Action{Kind: Remove, LineID: "cpu"}, "")
	reject(t, withoutCPU, Action{Kind: SetQuantity, LineID: "disk-0", Quantity: 2}, "", ErrStarterIncomplete)
	apply(t, withoutCPU, Action{Kind: Remove, LineID: "disk-0"}, "")
}

func TestRejectMalformedActionsAndPreserveUnresolvedLines(t *testing.T) {
	lines := []Line{{ID: "old", SKU: "disappeared", Quantity: 1, Owned: true}}
	reject(t, lines, Action{Kind: "inspect"}, "", ErrInvalidAction)
	reject(t, lines, Action{Kind: Remove, LineID: "missing"}, "", ErrLineNotFound)
	reject(t, lines, Action{Kind: Add, SKU: "R1", Quantity: 0}, "r", ErrInvalidQuantity)
	reject(t, lines, Action{Kind: SetQuantity, LineID: "old", Quantity: -1}, "", ErrInvalidQuantity)
	reject(t, lines, Action{Kind: Add, SKU: "missing", Quantity: 1, Owned: true}, "new", ErrUnknownSKU)
	reject(t, lines, Action{Kind: Add, SKU: "G-sold", Quantity: 1}, "gpu", ErrNotAvailable)
	reject(t, lines, Action{Kind: Add, SKU: "G1", Quantity: 2}, "gpu", ErrRepeatNotAllowed)
	reject(t, lines, Action{Kind: Add, SKU: "G-sold", Quantity: 1, Owned: true}, "old", ErrInvalidLine)
	reject(t, lines, Action{Kind: Add, SKU: "G-sold", Quantity: 1, Owned: true}, " ", ErrInvalidLine)
	reject(t, append(slices.Clone(lines), lines[0]), Action{Kind: Remove, LineID: "old"}, "", ErrInvalidLine)
	got := apply(t, lines, Action{Kind: Add, SKU: "G-sold", Quantity: 1, Owned: true}, "gpu")
	if len(got) != 2 || got[0] != lines[0] || !got[1].Owned {
		t.Fatalf("owned addition = %+v", got)
	}
	if got := apply(t, got, Action{Kind: Remove, LineID: "old"}, ""); len(got) != 1 || got[0].ID != "gpu" {
		t.Fatalf("removing unresolved line = %+v", got)
	}
	got[0].Quantity = 2
	if lines[0].Quantity != 1 {
		t.Fatal("successful result aliases original input")
	}
}

// platformFixture models a four-slot board and two DIMMs per kit.
// Product compatibility and waiting semantics are implemented in M04.
func platformFixture(lines []Line) (state string, dimms int64) {
	cpu := false
	for _, line := range lines {
		switch line.Category {
		case "cpu":
			cpu = true
		case "memory":
			dimms += 2 * line.Quantity
		}
	}
	switch {
	case !cpu:
		return "waiting", dimms
	case dimms > 4:
		return "conflict", dimms
	default:
		return "pass", dimms
	}
}
