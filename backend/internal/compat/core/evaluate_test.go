package core

import (
	"errors"
	"math"
	"reflect"
	"testing"
)

func TestEvaluate(t *testing.T) {
	failure := errors.New("formula failure")
	tests := []struct {
		name    string
		applies Applicability
		ready   bool
		types   []string
		args    []any
		result  Status
		err     error
		want    Status
		called  bool
		bad     bool
	}{
		{name: "inapplicable before readiness", applies: Inapplicable, want: NotApplicable},
		{name: "pending before unknown applicability", want: Pending},
		{name: "unknown applicability", ready: true, want: Unknown},
		{name: "missing input", applies: Applicable, ready: true, types: []string{"n"}, args: []any{nil}, want: Unknown},
		{name: "zero false and confirmed empty list", applies: Applicable, ready: true, types: []string{"n", "b", "s[]"}, args: []any{0, false, []string{}}, result: Pass, want: Pass, called: true},
		{name: "nested and optional types", applies: Applicable, ready: true, types: []string{"s[][]", "map", "s[]?", "r"}, args: []any{[][]string{{"HDMI"}}, map[string]int{}, []string(nil), Results{}}, result: Conflict, want: Conflict, called: true},
		{name: "partially missing array", applies: Applicable, ready: true, types: []string{"n[]"}, args: []any{[]any{0, nil}}, want: Unknown},
		{name: "invalid nested value", applies: Applicable, ready: true, types: []string{"s[][]"}, args: []any{[][]string{{" "}}}, want: Unknown, bad: true},
		{name: "nan", applies: Applicable, ready: true, types: []string{"n"}, args: []any{math.NaN()}, want: Unknown, bad: true},
		{name: "positive infinity", applies: Applicable, ready: true, types: []string{"n"}, args: []any{math.Inf(1)}, want: Unknown, bad: true},
		{name: "negative", applies: Applicable, ready: true, types: []string{"n"}, args: []any{-1}, want: Unknown, bad: true},
		{name: "non-object map", applies: Applicable, ready: true, types: []string{"map"}, args: []any{map[int]string{}}, want: Unknown, bad: true},
		{name: "bad type even if optional", applies: Applicable, ready: true, types: []string{"other?"}, args: []any{nil}, want: Unknown, bad: true},
		{name: "argument count", applies: Applicable, ready: true, types: []string{"n"}, want: Unknown, bad: true},
		{name: "unknown formula outcome", applies: Applicable, ready: true, result: Unknown, want: Unknown, called: true},
		{name: "unset formula result", applies: Applicable, ready: true, want: Unknown, called: true, bad: true},
		{name: "formula failure", applies: Applicable, ready: true, err: failure, want: Unknown, called: true, bad: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			called := false
			rule := Rule{ID: "test", Types: test.types, Formula: func([]any) (Status, error) {
				called = true
				return test.result, test.err
			}}
			got, err := Evaluate(rule, test.applies, test.ready, test.args)
			if got != test.want || called != test.called || (err != nil) != test.bad {
				t.Fatalf("got status=%q called=%t err=%v; want %q, called=%t, hasError=%t", got, called, err, test.want, test.called, test.bad)
			}
			if test.err != nil && !errors.Is(err, test.err) {
				t.Fatalf("formula error not preserved: %v", err)
			}
		})
	}
}

func TestEvaluatePairBothDirectionsAndRemoval(t *testing.T) {
	rule := Rule{ID: "01.1", Reason: "gpu-length", Types: []string{"n", "n"}, Required: true, Formula: func(args []any) (Status, error) {
		if args[1].(int) > args[0].(int) {
			return Conflict, nil
		}
		return Pass, nil
	}}
	fields := []Field{{First, "limit"}, {Second, "length"}}
	chassis := Part{ID: "case-1", Fields: map[string]any{"limit": 305}}
	gpu := Part{ID: "gpu-1", Fields: map[string]any{"length": 306}}
	a, err := EvaluatePair(rule, fields, DirectionA, chassis, gpu, Applicable)
	if err != nil {
		t.Fatal(err)
	}
	b, err := EvaluatePair(rule, fields, DirectionB, gpu, chassis, Applicable)
	if err != nil {
		t.Fatal(err)
	}
	if a.Status != Conflict || !reflect.DeepEqual(a, b) {
		t.Fatalf("direction A=%+v and B=%+v", a, b)
	}
	summary := Summarize([]Check{a, b})
	if summary.Status != Conflict || len(summary.Required) != 1 || summary.Required[0].Reason != rule.Reason {
		t.Fatalf("duplicated or missing reason: %+v", summary)
	}
	pending, err := EvaluatePair(rule, fields, DirectionB, gpu, Part{}, Applicable)
	summary = Summarize([]Check{pending})
	if err != nil || summary.Status != Pending || len(summary.Required) != 0 {
		t.Fatalf("after removal: %+v, %v", summary, err)
	}
}

func TestSummarizePrecedenceAndEmptyApplicableSet(t *testing.T) {
	tests := []struct {
		want   Status
		states []Status
	}{
		{NotApplicable, nil},
		{NotApplicable, []Status{NotApplicable}},
		{Pass, []Status{Pass, NotApplicable}},
		{Pending, []Status{NotApplicable, Pending, Pass}},
		{Unknown, []Status{Pending, Unknown, Pass}},
		{Conflict, []Status{Unknown, Conflict, Pending}},
	}
	for _, test := range tests {
		var checks []Check
		for _, state := range test.states {
			checks = append(checks, Check{Required: true, Status: state})
		}
		checks = append(checks, Check{Reason: "advisory", Status: Conflict})
		summary := Summarize(checks)
		if summary.Status != test.want || len(summary.Advisories) != 1 {
			t.Errorf("%v: got %+v, want %s and one advisory", test.states, summary, test.want)
		}
	}
}

func TestSummarizeKeepsDistinctAffectedRows(t *testing.T) {
	reversed := []string{"gpu", "case"}
	checks := []Check{
		{RuleID: "first", Reason: "fit", Status: Unknown, Required: true, PartIDs: reversed},
		{RuleID: "second", Reason: "fit", Status: Conflict, Required: true, PartIDs: []string{"case", "gpu"}},
		{RuleID: "third", Reason: "fit", Status: Conflict, Required: true, PartIDs: []string{"case", "card"}},
	}
	result := Summarize(checks)
	if len(result.Required) != 2 || result.Required[0].RuleID != "second" || result.Required[1].RuleID != "third" {
		t.Fatalf("unexpected diagnostics: %+v", result)
	}
	if reversed[0] != "gpu" {
		t.Fatal("summarizing mutated the input")
	}
}

func TestResultsLookup(t *testing.T) {
	results := Results{"01.1": NotApplicable, "01.2": Pending}
	if results.Lookup("01.1") != NotApplicable || results.Lookup("01.2") != Pending || results.Lookup("01.3") != Unknown {
		t.Fatalf("unexpected lookup from %v", results)
	}
}
