package memory

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/platform"
)

func TestT03_1NormalizeSpeed(t *testing.T) {
	for _, test := range []struct {
		source SourceSpeed
		want   uint
	}{
		{SourceSpeed{6000, Transfers}, 6000},
		{SourceSpeed{6000, DDRClass}, 6000},
		{SourceSpeed{6000, DDRClassMHz}, 6000},
		{SourceSpeed{3000, DDRClockMHz}, 6000},
		{SourceSpeed{6000, UnqualifiedMHz}, 0},
		{SourceSpeed{^uint(0), DDRClockMHz}, 0},
	} {
		got := NormalizeSpeed(test.source)
		if got.SourceSpeed != test.source || got.MTs != test.want {
			t.Errorf("NormalizeSpeed(%v) = %v, want %d with source preserved", test.source, got, test.want)
		}
	}
}

func baseline() Input {
	expo := Profile{EXPO, 6000}
	return Input{
		Layout: platform.Layout{
			CPUID: "cpu", BoardID: "board", MemoryIDs: []string{"ram-a", "ram-b"},
			CPU: "cpu", Revision: "R1", InstalledBIOS: "F3",
			CPUSupport: []string{"cpu/R1/F3"}, SupportComplete: true, Releases: []string{"F1", "F3"},
			Fixed: core.Results{"23.1": core.Pass, "24.1": core.Pass, "24.2": core.Pass, "34.1": core.Pass,
				"34.2": core.Pass, "34.4": core.NotApplicable, "34.5": core.Pass, "34.6": core.Pass},
			Modules: 2, Rank: "1Rx8",
			ControllerMTs: map[string]uint{"1x1R": 5600, "1x2R": 4800, "2x1R": 4800},
			Current: platform.FirmwareEvidence{
				StockMode: core.Pass, Complete: true, BoardMaxMTs: 5600,
				BoardProfiles: []string{"4800", "5600"}, CPUProfiles: []string{"4800", "5600"},
				ModuleSPD: [][]string{{"4800", "5600"}, {"4800", "5600"}},
				Profiles:  []platform.Profile{{Code: "4800", MTs: 4800}, {Code: "5600", MTs: 5600}},
			},
		},
		DIMMsPerChannel: 1, TargetMTs: 6000, Kit: "kit", CPUSeries: "series", OneKit: true,
		KitOC: Profiles{Values: []Profile{expo}, Complete: true},
		Current: BoardOC{
			Profiles:  Profiles{Values: []Profile{expo}, Complete: true},
			LimitsMTs: map[Population]uint{{1, "1Rx8"}: 6000, {1, "2Rx8"}: 6000, {2, "1Rx8"}: 5600},
			QVL:       []QVLEntry{{"kit", 2, "series", expo}},
		},
	}
}

func TestMemoryModes(t *testing.T) {
	tests := []struct {
		name      string
		change    func(*Input)
		launch    core.Status
		target    core.Status
		stock, oc uint
		qvl       bool
	}{
		{"T03-2 EXPO with QVL and dual rank", func(in *Input) { in.Layout.Rank = "2Rx8" }, core.Pass, core.Pass, 4800, 6000, true},
		{"T03-3 stock selected", func(in *Input) { in.TargetMTs = 4800; in.Layout.Rank = "2Rx8" }, core.Pass, core.Pass, 4800, 0, false},
		{"T03-4 incompatible families", func(in *Input) { in.Current.Profiles.Values = []Profile{{XMP, 6000}} }, core.Pass, core.Conflict, 5600, 0, false},
		{"T03-4 incomplete families", func(in *Input) { in.Current.Profiles = Profiles{Values: []Profile{{XMP, 6000}}} }, core.Pass, core.Unknown, 5600, 0, false},
		{"T03-5 two DIMMs per channel", func(in *Input) {
			in.DIMMsPerChannel = 2
			in.Layout.Modules = 4
			in.Layout.Current.ModuleSPD = append(in.Layout.Current.ModuleSPD, []string{"4800", "5600"}, []string{"4800", "5600"})
		}, core.Pass, core.Conflict, 4800, 0, false},
		{"T03-6 disjoint complete JEDEC", func(in *Input) { in.Layout.Current.ModuleSPD[1] = []string{"4000"} }, core.Conflict, core.Conflict, 0, 0, false},
		{"T03-6 disjoint incomplete JEDEC", func(in *Input) {
			in.Layout.Current.ModuleSPD[1] = []string{"4000"}
			in.Layout.Current.Complete = false
		}, core.Unknown, core.Unknown, 0, 0, false},
		{"single rank uses actual per-channel limit", func(in *Input) {}, core.Pass, core.Pass, 5600, 6000, true},
		{"QVL entry for other series", func(in *Input) { in.CPUSeries = "other" }, core.Pass, core.Pass, 5600, 6000, false},
		{"same family at another speed", func(in *Input) { in.KitOC.Values = []Profile{{EXPO, 6200}} }, core.Pass, core.Conflict, 5600, 0, false},
		{"mixed kits cannot inherit QVL", func(in *Input) { in.OneKit = false }, core.Pass, core.Pass, 5600, 6000, false},
		{"lowest common OC at or above minimum", func(in *Input) {
			in.Current.Profiles.Values = []Profile{{EXPO, 6400}, {EXPO, 6200}}
			in.KitOC.Values = slices.Clone(in.Current.Profiles.Values)
			in.Current.LimitsMTs[Population{1, "1Rx8"}] = 6400
		}, core.Pass, core.Pass, 5600, 6200, false},
		{"common OC above board limit", func(in *Input) {
			in.Current.Profiles.Values = []Profile{{EXPO, 6400}}
			in.KitOC.Values = slices.Clone(in.Current.Profiles.Values)
		}, core.Pass, core.Conflict, 5600, 0, false},
		{"unknown OC limit", func(in *Input) { in.Current.LimitsMTs = nil }, core.Pass, core.Unknown, 5600, 0, false},
		{"installed BIOS overrides OC evidence", func(in *Input) {
			in.ByBIOS = map[string]BoardOC{"F3": {Profiles: Profiles{Complete: true}}}
		}, core.Pass, core.Conflict, 5600, 0, false},
		{"missing stock evidence for one module", func(in *Input) { in.Layout.Current.ModuleSPD = in.Layout.Current.ModuleSPD[:1] }, core.Unknown, core.Unknown, 0, 0, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := baseline()
			test.change(&input)
			for range 2 {
				got, err := Evaluate(input)
				if err != nil {
					t.Fatal(err)
				}
				var stock, oc uint
				if got.Launch.Profile != nil {
					stock = got.Launch.Profile.MTs
				}
				if got.OC != nil {
					oc = got.OC.MTs
				}
				if got.Launch.Check.Status != test.launch || got.TargetStatus != test.target ||
					stock != test.stock || oc != test.oc || got.QVLMatch != test.qvl {
					t.Fatalf("got %+v, stock %d and OC %d", got, stock, oc)
				}
				if test.oc > 0 && (!strings.Contains(got.Warning, strconv.FormatUint(uint64(test.oc), 10)) || !strings.Contains(got.Warning, "EXPO") || !strings.Contains(got.Warning, "не гарантируется")) {
					t.Fatalf("unexpected OC warning: %q", got.Warning)
				}
				if test.oc == 0 && got.Warning != "" {
					t.Fatalf("unexpected warning for stock: %q", got.Warning)
				}
				slices.Reverse(input.Layout.MemoryIDs)
				slices.Reverse(input.Layout.Current.ModuleSPD)
			}
		})
	}
}

func TestUnconfirmedBIOSRetainsConsultation(t *testing.T) {
	in := baseline()
	in.Layout.InstalledBIOS = ""
	in.Layout.ByVersion = map[string]platform.FirmwareEvidence{"F3": in.Layout.Current}
	got, err := Evaluate(in)
	if err != nil || got.Launch.Check.Status != core.Unknown || got.OC != nil ||
		got.Launch.Notice == nil || got.Launch.Notice.Action != platform.ConsultSeller || got.Launch.Notice.Version != "F3" {
		t.Fatalf("got %+v, %v", got, err)
	}
}
