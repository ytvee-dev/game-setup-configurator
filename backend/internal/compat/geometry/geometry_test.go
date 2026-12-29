package geometry

import (
	"bufio"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
)

func TestRegistryExamples(t *testing.T) {
	file, err := os.Open("testdata/registry.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	covered := make(map[string]bool)
	for scanner.Scan() {
		var row []json.RawMessage
		if err := json.Unmarshal(scanner.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		var name string
		var pass bool
		var args []any
		for i, target := range []any{&name, &pass, &args} {
			if err := json.Unmarshal(row[i], target); err != nil {
				t.Fatal(err)
			}
		}
		id := name[:len(name)-1]
		covered[id] = true
		if rules[id].kind == Summary {
			results := make(core.Results)
			for dependency, value := range args[0].(map[string]any) {
				results[dependency] = outcome(value.(bool))
			}
			args[0] = results
		}
		t.Run(name+"/"+string(outcome(pass)), func(t *testing.T) {
			got, _, err := Evaluate(id, core.Applicable, true, args...)
			if err != nil || got != outcome(pass) {
				t.Fatalf("Evaluate = %v, %v; want %v", got, err, outcome(pass))
			}
		})
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	for id := range rules {
		if !covered[id] {
			t.Errorf("missing registry example for %s", id)
		}
	}
}

func TestGPUCableConflictBothDirectionsAndAfterRemoval(t *testing.T) {
	casePart := core.Part{ID: "case", Fields: map[string]any{"side": 189, "maxHeight": 140}}
	gpu := core.Part{ID: "gpu", Fields: map[string]any{"height": 140, "plug": 15, "straight": 35}}
	height, _, err := EvaluatePair("01.12", []core.Field{{Side: core.First, Name: "maxHeight"}, {Side: core.Second, Name: "height"}},
		core.DirectionA, casePart, gpu, core.Applicable)
	if err != nil || height.Status != core.Pass {
		t.Fatalf("height = %+v, %v", height, err)
	}

	fields := []core.Field{
		{Side: core.First, Name: "side"}, {Side: core.Second, Name: "height"},
		{Side: core.Second, Name: "plug"}, {Side: core.Second, Name: "straight"},
	}
	a, _, err := EvaluatePair("01.5", fields, core.DirectionA, casePart, gpu, core.Applicable)
	if err != nil || a.Status != core.Conflict || a.Reason != "gpu_side_panel" {
		t.Fatalf("direction A = %+v, %v", a, err)
	}
	b, _, err := EvaluatePair("01.5", fields, core.DirectionB, gpu, casePart, core.Applicable)
	if err != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("direction B = %+v, %v; want %+v", b, err, a)
	}
	summary := core.Summarize([]core.Check{height, a, b})
	if summary.Status != core.Conflict || len(summary.Required) != 1 {
		t.Fatalf("summary = %+v; want one cable conflict", summary)
	}
	pending, _, err := EvaluatePair("01.5", fields, core.DirectionA, casePart, core.Part{}, core.Applicable)
	if err != nil || pending.Status != core.Pending {
		t.Fatalf("after removal = %+v, %v", pending, err)
	}
}

func TestGeometryBoundaries(t *testing.T) {
	tests := []struct {
		name, id string
		kind     Kind
		status   core.Status
		args     []any
	}{
		{"bare cooler fits at zero", "07.1", Required, core.Pass, []any{165, 165, 0, 0}},
		{"one millimeter over", "07.1", Required, core.Conflict, []any{165, 166, 0, 0}},
		{"four millimeters warns", "07.4", Advisory, core.Conflict, []any{165, 161, 0, nil}},
		{"five millimeters passes", "07.4", Advisory, core.Pass, []any{165, 160, 0, nil}},
		{"explicit margin replaces default", "07.4", Advisory, core.Pass, []any{165, 161, 0, 3}},
		{"incomplete partition", "01.11", Required, core.Unknown, []any{[]string{"P1"}, []string{"P2"}, false}},
		{"unknown GPU limit for chosen format", "01.1", Required, core.Unknown, []any{305, map[string]int{"ATX": 230}, 288, "SFX", 0, 0}},
		{"length equals limit after intrusion", "01.1", Required, core.Pass, []any{305, nil, 290, nil, 15, 0}},
		{"missing radiator dimensions", "07.3", Required, core.Unknown, []any{[]int{400, 140, 65}, nil}},
		{"air only needs no radiator mounts", "М02б", Required, core.NotApplicable, []any{[]string{"air", "air"}, nil, nil, nil}},
		{"incomplete cooling support", "27.2", Required, core.Unknown, []any{"CPU1", "boost", []string{"CPU1:stock"}, false}},
		{"no matching thermal test", "27.3", Required, core.Unknown, []any{nil, nil, false}},
		{"separate cooler", "27.4", Required, core.NotApplicable, []any{nil, false}},
		{"mounting caution remains advice", "05.2", Mounting, core.Conflict, []any{410, 400, true}},
		{"post assembly test remains separate", "27.5", AfterAssembly, core.Conflict, []any{95, 96, true}},
		{"unknown fan lift", "47.1", Required, core.Unknown, []any{nil, nil, nil, true}},
		{"fixed fan with known clearance", "47.1", Required, core.Pass, []any{32, 32, nil, true}},
		{"card thickness missing is not zero", "01.6", Required, core.Unknown, []any{50, nil}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			status, kind, err := Evaluate(test.id, core.Applicable, true, test.args...)
			if err != nil || status != test.status || kind != test.kind {
				t.Fatalf("Evaluate = %v, %v, %v; want %v, %v", status, kind, err, test.status, test.kind)
			}
		})
	}
	status, _, err := Evaluate("07.2", core.Inapplicable, true)
	if err != nil || status != core.NotApplicable {
		t.Fatalf("radiator check on air = %v, %v", status, err)
	}
	status, _, err = Evaluate("01.1", core.Applicable, true, nil, map[string]any{"SFX": "305"}, 288, "SFX", 0, 0)
	if err == nil || status != core.Unknown {
		t.Fatalf("wrong type in format limit = %v, %v", status, err)
	}
	status, _, err = Evaluate("02.1", core.Applicable, true, core.Results{"03.1": core.Conflict})
	if err != nil || status != core.Conflict {
		t.Fatalf("summary known conflict = %v, %v", status, err)
	}
}

func TestFitPSUFormats(t *testing.T) {
	limits := map[string]float64{"ATX": 230, "SFX": 305}
	options, err := FitPSUFormats([]string{"SFX-L", "ATX", "SFX", "SFX"}, true, 288, 0, 0, limits)
	want := PSUOptions{Status: core.Pending, Fitting: []string{"SFX"}, Unknown: []string{"SFX-L"}}
	if err != nil || !reflect.DeepEqual(options, want) {
		t.Fatalf("conditional formats = %+v, %v; want %+v", options, err, want)
	}
	options, err = FitPSUFormats([]string{"ATX"}, false, 288, 0, 0, limits)
	if err != nil || options.Status != core.Unknown {
		t.Fatalf("incomplete formats = %+v, %v", options, err)
	}
	options, err = FitPSUFormats([]string{"ATX"}, true, 288, 0, 0, limits)
	if err != nil || options.Status != core.Conflict {
		t.Fatalf("all known formats fail = %+v, %v", options, err)
	}
}
