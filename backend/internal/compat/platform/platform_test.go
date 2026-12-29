package platform

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
)

func TestRegistry(t *testing.T) {
	file, err := os.Open("testdata/registry.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	covered := map[string]bool{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var row struct {
			ID, Direction string
			Args          []any
			Second        []bool
			Status        core.Status
		}
		if err := json.Unmarshal(scanner.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		covered[row.ID] = true
		t.Run(fmt.Sprintf("%s%s/%s", row.ID, row.Direction, row.Status), func(t *testing.T) {
			if row.ID == "М05" || row.ID == "14.1" {
				results := core.Results{}
				for id, value := range row.Args[0].(map[string]any) {
					switch v := value.(type) {
					case bool:
						results[id] = outcome(v)
					case string:
						results[id] = core.Status(v)
					}
				}
				row.Args[0] = results
			}
			status, _, err := Evaluate(row.ID, core.Applicable, true, row.Args...)
			if err != nil || status != row.Status {
				t.Errorf("status=%s, err=%v, want %s", status, err, row.Status)
			}
			if row.Direction == "" {
				return
			}
			first := core.Part{ID: "first", Fields: map[string]any{}}
			second := core.Part{ID: "second", Fields: map[string]any{}}
			fields := make([]core.Field, len(row.Args))
			for i, arg := range row.Args {
				label := fmt.Sprintf("field_%d", i)
				fields[i] = core.Field{Name: label, Side: core.First}
				if row.Second[i] {
					fields[i].Side = core.Second
					second.Fields[label] = arg
				} else {
					first.Fields[label] = arg
				}
			}
			direction := core.DirectionA
			if row.Direction == "B" {
				direction = core.DirectionB
				first, second = second, first
			}
			check, _, err := EvaluatePair(row.ID, fields, direction, first, second, core.Applicable)
			if err != nil || check.Status != row.Status {
				t.Errorf("pair check=%+v, err=%v, want %s", check, err, row.Status)
			}
		})
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if len(covered) != len(rules) {
		t.Fatalf("covered %d of %d rules", len(covered), len(rules))
	}
}

func baseline() Layout {
	data := FirmwareEvidence{
		StockMode: core.Pass, BoardProfiles: []string{"fast", "base"}, CPUProfiles: []string{"fast", "base"},
		ModuleSPD: [][]string{{"base", "fast"}, {"base", "fast"}}, Profiles: []Profile{{"fast", 5600}, {"base", 4800}},
		Complete: true, BoardMaxMTs: 5600,
	}
	return Layout{
		CPUID: "cpu", BoardID: "board", MemoryIDs: []string{"ram-b", "ram-a"},
		CPU: "cpu-1", Revision: "R1", CPUSupport: []string{"cpu-1/R1/0301/1000"}, SupportComplete: true,
		Releases: []string{"9", "0301", "0500", "1000"},
		Fixed:    core.Results{"23.1": core.Pass, "24.1": core.Pass, "24.2": core.Pass, "34.1": core.Pass, "34.2": core.Pass, "34.4": core.NotApplicable, "34.5": core.Pass, "34.6": core.Pass},
		Modules:  2, Rank: "2Rx8", ControllerMTs: map[string]uint{"2x2R": 4800},
		ByVersion: map[string]FirmwareEvidence{"0301": data, "0500": data},
	}
}

func TestLaunch(t *testing.T) {
	tests := []struct {
		name    string
		change  func(*Layout)
		status  core.Status
		bios    core.Status
		notice  BIOSAction
		profile string
	}{
		{"out of box", func(in *Layout) { in.InstalledBIOS = "0301" }, core.Pass, core.Pass, "", "base"},
		{"unknown BIOS eligible for consultation", func(in *Layout) {}, core.Unknown, core.Unknown, ConsultSeller, ""},
		{"known old release uses chronology", func(in *Layout) { in.InstalledBIOS = "9" }, core.Conflict, core.Conflict, UpdateRequired, ""},
		{"exclusive removal boundary", func(in *Layout) { in.InstalledBIOS = "1000" }, core.Conflict, core.Conflict, "", ""},
		{"second support window", func(in *Layout) {
			in.CPUSupport = append(in.CPUSupport, "cpu-1/R1/2000")
			in.ByVersion["2000"] = in.ByVersion["0301"]
			in.InstalledBIOS = "2000"
		}, core.Pass, core.Pass, "", "base"},
		{"explicit first version without chronology", func(in *Layout) { in.Releases = nil; in.InstalledBIOS = "0301" }, core.Pass, core.Pass, "", "base"},
		{"unlisted version never sorted lexically", func(in *Layout) { in.InstalledBIOS = "0302" }, core.Unknown, core.Unknown, "", ""},
		{"wrong revision", func(in *Layout) { in.Revision = "R2" }, core.Conflict, core.Unknown, "", ""},
		{"missing revision", func(in *Layout) { in.Revision = "" }, core.Unknown, core.Unknown, "", ""},
		{"incomplete support list", func(in *Layout) { in.Revision = "R2"; in.SupportComplete = false }, core.Unknown, core.Unknown, "", ""},
		{"incomplete list still confirms entry", func(in *Layout) { in.SupportComplete = false }, core.Unknown, core.Unknown, ConsultSeller, ""},
		{"missing passport", func(in *Layout) { delete(in.Fixed, "34.1") }, core.Unknown, core.Unknown, "", ""},
		{"confirmed separate RAM conflict", func(in *Layout) { in.Fixed["34.2"] = core.Conflict }, core.Conflict, core.Unknown, "", ""},
		{"DIMM missing", func(in *Layout) { in.MemoryIDs = nil }, core.Pending, core.Unknown, "", ""},
		{"all revisions and versions", func(in *Layout) {
			in.Revision = ""
			in.CPUSupport = []string{"cpu-1/all/all"}
			in.Current = in.ByVersion["0301"]
		}, core.Pass, core.Pass, "", "base"},
		{"only all-to bounds do not prove an upgrade", func(in *Layout) { in.CPUSupport = []string{"cpu-1/R1/all/1000"} }, core.Unknown, core.Unknown, "", ""},
		{"version-specific proof is needed", func(in *Layout) { in.Current = in.ByVersion["0301"]; in.ByVersion = nil }, core.Unknown, core.Unknown, "", ""},
		{"power mode unconfirmed", func(in *Layout) {
			for v, data := range in.ByVersion {
				data.StockMode = core.Unknown
				in.ByVersion[v] = data
			}
		}, core.Unknown, core.Unknown, "", ""},
		{"cannot combine SPD with a different supported profile", func(in *Layout) {
			in.InstalledBIOS = "0301"
			data := in.ByVersion["0301"]
			data.ModuleSPD = [][]string{{"fast"}, {"fast"}}
			in.ByVersion["0301"] = data
		}, core.Conflict, core.Pass, "", ""},
		{"no mixed-rank specification", func(in *Layout) { in.InstalledBIOS = "0301"; in.Rank = "mixed" }, core.Unknown, core.Pass, "", ""},
		{"missing DIMM SPD", func(in *Layout) {
			in.InstalledBIOS = "0301"
			data := in.ByVersion["0301"]
			data.ModuleSPD = [][]string{{"base"}, nil}
			in.ByVersion["0301"] = data
		}, core.Unknown, core.Pass, "", ""},
		{"incomplete SPD lists", func(in *Layout) {
			in.InstalledBIOS = "0301"
			data := in.ByVersion["0301"]
			data.ModuleSPD = [][]string{{"fast"}, {"base"}}
			data.Complete = false
			in.ByVersion["0301"] = data
		}, core.Unknown, core.Pass, "", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			in := baseline()
			test.change(&in)
			got, err := EvaluateLaunch(in)
			if err != nil || got.Check.Status != test.status || got.BIOS != test.bios {
				t.Fatalf("got %+v, err=%v; want M05 %s and BIOS %s", got, err, test.status, test.bios)
			}
			var action BIOSAction
			if got.Notice != nil {
				action = got.Notice.Action
				if got.Notice.Version != "0301" || got.Notice.Message == "" || (action == ConsultSeller && got.Notice.Question == "") {
					t.Errorf("invalid BIOS notice: %+v", got.Notice)
				}
			}
			if action != test.notice {
				t.Errorf("notice=%+v, want %s", got.Notice, test.notice)
			}
			profile := ""
			if got.Profile != nil {
				profile = got.Profile.Code
			}
			if profile != test.profile {
				t.Errorf("profile=%q, want %q", profile, test.profile)
			}
			if len(in.MemoryIDs) == 2 {
				in.MemoryIDs[0], in.MemoryIDs[1] = in.MemoryIDs[1], in.MemoryIDs[0]
				reversed, err := EvaluateLaunch(in)
				if err != nil || fmt.Sprint(got.Check) != fmt.Sprint(reversed.Check) {
					t.Errorf("selection order changed result: %+v, %v", reversed, err)
				}
			}
		})
	}
}

func TestNoGamingBenchmarkRule(t *testing.T) {
	if _, _, err := Evaluate("12.4", core.Applicable, true); err == nil {
		t.Fatal("12.4 must not produce a compatibility result")
	}
	if status, kind, err := Evaluate("12.3", core.Inapplicable, true); status != core.NotApplicable || kind != Requested || err != nil {
		t.Fatalf("unrequested Resizable BAR: %s %s %v", status, kind, err)
	}
}
