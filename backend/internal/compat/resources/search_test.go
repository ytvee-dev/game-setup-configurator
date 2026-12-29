package resources

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
)

func TestSearchKeepsGPUActiveInEitherOrder(t *testing.T) {
	gpu := Group{ID: "gpu", Complete: true, Options: []Option{
		{ID: "PCIEX16_2", Takes: []string{"PCIEX16_2"}},
	}}
	ssd := Group{ID: "ssd", Complete: true, Options: []Option{
		{ID: "M.2_3", Takes: []string{"M.2_3"}, Disables: []string{"PCIEX16_2"}},
		{ID: "M.2_4", Takes: []string{"M.2_4"}, Disables: []string{"SATA_1"}},
	}}
	for _, groups := range [][]Group{{ssd, gpu}, {gpu, ssd}} {
		got, err := Search(groups, nil, nil)
		want := &Layout{
			Assignments: map[string]string{"gpu": "PCIEX16_2", "ssd": "M.2_4"},
			Occupied:    []string{"M.2_4", "PCIEX16_2"},
			Disabled:    []string{"SATA_1"},
		}
		if err != nil || got.Status != core.Pass || !reflect.DeepEqual(got.Layout, want) {
			t.Fatalf("М04: got %+v and %v, want %+v", got, err, want)
		}
	}
	if ssd.Options[0].ID != "M.2_3" {
		t.Fatal("search modified the input")
	}

	// Removing the GPU reopens the preferred candidate. Reverse the group IDs
	// to also exercise a previously selected option disabling a later claim.
	gpu.ID, ssd.ID = "z-gpu", "a-ssd"
	got, err := Search([]Group{gpu, ssd}, nil, nil)
	if err != nil || got.Status != core.Pass || got.Layout.Assignments["a-ssd"] != "M.2_4" {
		t.Fatalf("earlier disable: got %+v, %v", got, err)
	}
	got, err = Search([]Group{ssd}, nil, nil)
	if err != nil || got.Status != core.Pass || got.Layout.Assignments["a-ssd"] != "M.2_3" {
		t.Fatalf("after removal: got %+v, %v", got, err)
	}
}

func TestSearchListCompleteness(t *testing.T) {
	port := Option{ID: "SATA_1", Takes: []string{"SATA_1"}}
	first := Group{ID: "first", Complete: true, Options: []Option{port}}
	second := Group{ID: "second", Complete: true, Options: []Option{port}}
	partial := Group{ID: "partial"}
	for _, tc := range []struct {
		name   string
		groups []Group
		fixed  []core.Check
		want   core.Status
	}{
		{"same port in two full lists", []Group{first, second}, nil, core.Conflict},
		{"independent full contradiction", []Group{partial, first, second}, nil, core.Conflict},
		{"complete empty group", []Group{partial, {ID: "empty", Complete: true}}, nil, core.Conflict},
		{"no known option", []Group{partial}, nil, core.Unknown},
		{"only known option clashes", []Group{first, {ID: "other", Options: []Option{port}}}, nil, core.Unknown},
		{"confirmed option in partial group", []Group{{ID: "other", Options: []Option{port}}}, nil, core.Pass},
		{"independent conflict", []Group{partial}, []core.Check{{Required: true, Status: core.Conflict}}, core.Conflict},
		{"empty build", nil, nil, core.NotApplicable},
		{"missing component", nil, []core.Check{{Required: true, Status: core.Pending}}, core.Pending},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Search(tc.groups, tc.fixed, nil)
			if err != nil || got.Status != tc.want {
				t.Fatalf("got %+v and %v, want %s", got, err, tc.want)
			}
			if (tc.want == core.Conflict || tc.want == core.Unknown) && got.Layout != nil {
				t.Fatalf("unconfirmed layout returned: %+v", got.Layout)
			}
		})
	}
}

func TestSearchReservesUSBForController(t *testing.T) {
	usb1 := Option{ID: "USB1", Takes: []string{"USB1"}}
	usb2 := Option{ID: "USB2", Takes: []string{"USB2"}}
	controller := Group{ID: "37.6", Complete: true, Options: []Option{usb1}}
	panel := Group{ID: "03.2", Complete: true, Optional: true, Options: []Option{usb1}}
	for _, groups := range [][]Group{{panel, controller}, {controller, panel}} {
		got, err := Search(groups, nil, nil)
		wantAdvisories := map[string]core.Status{"03.2": core.Conflict}
		if err != nil || got.Status != core.Pass || got.Layout.Assignments["37.6"] != "USB1" ||
			!reflect.DeepEqual(got.UnassignedOptional, wantAdvisories) {
			t.Fatalf("COMP-05: got %+v and %v, want mandatory controller and one panel advisory", got, err)
		}
	}
	controller.Options = []Option{usb1, usb2}
	got, err := Search([]Group{panel, controller}, nil, nil)
	if err != nil || got.Status != core.Pass || len(got.UnassignedOptional) != 0 ||
		got.Layout.Assignments["37.6"] != "USB2" || got.Layout.Assignments["03.2"] != "USB1" {
		t.Fatalf("COMP-05 alternative: got %+v and %v, want both connections", got, err)
	}

	controller.Options = nil
	got, err = Search([]Group{panel, controller}, nil, nil)
	if err != nil || got.Status != core.Conflict || len(got.UnassignedOptional) != 0 {
		t.Fatalf("37.6: got %+v and %v, want controller conflict without panel advisory", got, err)
	}
}

func TestSearchUsesModeFromOneLayout(t *testing.T) {
	drive := ModeList{Complete: true, Modes: []PCIeMode{{Generation: 4, Lanes: 4}}}
	ssd := Group{ID: "ssd", Complete: true, Options: []Option{
		{ID: "M.2_1", Takes: []string{"M.2_1"}},
		{ID: "M.2_2", Takes: []string{"M.2_2"}},
	}}
	check := func(layout Layout) ([]core.Check, error) {
		slot := ModeList{Modes: []PCIeMode{{Generation: 4, Lanes: 2}}}
		if layout.Assignments["ssd"] == "M.2_2" {
			slot.Modes[0].Lanes = 4
		}
		status, _, err := MatchNVMe(slot, drive)
		return []core.Check{{RuleID: "35.3", Required: true, Status: status}}, err
	}
	got, err := Search([]Group{ssd}, nil, check)
	if err != nil || got.Status != core.Pass || !slices.Equal(got.Layout.Occupied, []string{"M.2_2"}) {
		t.Fatalf("35.3 alternate slot: got %+v, %v", got, err)
	}
	ssd.Options = ssd.Options[:1]
	got, err = Search([]Group{ssd}, nil, check)
	if err != nil || got.Status != core.Unknown || got.Layout != nil {
		t.Fatalf("35.3 partial: got %+v, %v", got, err)
	}
}

func TestSearchRejectsInvalidInput(t *testing.T) {
	groups := []Group{{ID: "same"}, {ID: "same", Optional: true}}
	got, err := Search(groups, nil, nil)
	if err == nil || got.Status != core.Unknown {
		t.Fatalf("duplicate group: got %+v, %v", got, err)
	}
	got, err = Search(nil, nil, func(Layout) ([]core.Check, error) {
		return nil, fmt.Errorf("invalid facts")
	})
	if err == nil || got.Status != core.Unknown {
		t.Fatalf("invalid check: got %+v, %v", got, err)
	}
}

func TestSearchKeepsPanelUncertaintySeparate(t *testing.T) {
	controller := Group{ID: "37.6", Complete: true, Options: []Option{
		{ID: "USB1", Takes: []string{"USB1"}},
	}}
	panel := Group{ID: "03.2", Complete: true, Optional: true, Options: []Option{
		{ID: "USB2", Takes: []string{"USB2"}},
	}}
	check := func(layout Layout) ([]core.Check, error) {
		status := core.Pass
		if layout.Assignments["03.2"] == "USB2" {
			status = core.Unknown
		}
		return []core.Check{{Required: true, Status: status}}, nil
	}
	got, err := Search([]Group{panel, controller}, nil, check)
	if err != nil || got.Status != core.Pass || got.Layout.Assignments["37.6"] != "USB1" ||
		!reflect.DeepEqual(got.UnassignedOptional, map[string]core.Status{"03.2": core.Unknown}) {
		t.Fatalf("unresolved panel: got %+v and %v, want controller pass with one unknown advisory", got, err)
	}

	panel.Options = append(panel.Options, Option{ID: "USB3", Takes: []string{"USB3"}})
	got, err = Search([]Group{panel, controller}, nil, check)
	if err != nil || got.Status != core.Pass || got.Layout.Assignments["03.2"] != "USB3" ||
		len(got.UnassignedOptional) != 0 {
		t.Fatalf("confirmed panel alternative: got %+v and %v", got, err)
	}
}

func TestSearchAccountsForIncompleteRequiredAssignmentsInPanelAdvisory(t *testing.T) {
	usb1 := Option{ID: "USB1", Takes: []string{"USB1"}}
	usb2 := Option{ID: "USB2", Takes: []string{"USB2"}}
	controller := Group{ID: "37.6", Options: []Option{usb1}}
	panel := Group{ID: "03.2", Complete: true, Optional: true, Options: []Option{usb1}}

	got, err := Search([]Group{panel, controller}, nil, nil)
	if err != nil || got.Status != core.Pass || got.Layout.Assignments["37.6"] != "USB1" ||
		!reflect.DeepEqual(got.UnassignedOptional, map[string]core.Status{"03.2": core.Unknown}) {
		t.Fatalf("incomplete controller options: got %+v and %v, want controller pass with one unknown advisory", got, err)
	}

	// A full, independent reservation proves the same panel shortage even
	// when another controller could use an option outside its known list.
	controller.Options = []Option{usb2}
	reservation := Group{ID: "reservation", Complete: true, Options: []Option{usb1}}
	got, err = Search([]Group{panel, controller, reservation}, nil, nil)
	if err != nil || got.Status != core.Pass ||
		!reflect.DeepEqual(got.UnassignedOptional, map[string]core.Status{"03.2": core.Conflict}) {
		t.Fatalf("confirmed reservation: got %+v and %v, want one confirmed panel shortage", got, err)
	}

	got, err = Search([]Group{panel, controller}, nil, nil)
	if err != nil || got.Status != core.Pass || got.Layout.Assignments["03.2"] != "USB1" ||
		len(got.UnassignedOptional) != 0 {
		t.Fatalf("confirmed assignments: got %+v and %v, want both connections", got, err)
	}
}
