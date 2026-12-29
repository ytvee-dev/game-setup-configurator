package geometry

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
)

type Kind string

const (
	Required      Kind = "required"
	Advisory      Kind = "advisory"
	Mounting      Kind = "mounting"
	AfterAssembly Kind = "after_assembly"
	Summary       Kind = "summary"
)

type definition struct {
	kind Kind
	rule core.Rule
}

// Evaluate applies a geometry rule to the confirmed inputs for one layout.
// Arguments follow the registry's direction A order for both directions.
func Evaluate(id string, applies core.Applicability, ready bool, values ...any) (core.Status, Kind, error) {
	def, ok := rules[id]
	if !ok {
		return core.Unknown, "", fmt.Errorf("unknown geometry rule %q", id)
	}
	status, err := core.Evaluate(def.rule, applies, ready, values)
	return status, def.kind, err
}

// EvaluatePair binds part fields in canonical order, independent of which
// part was selected first. The returned kind separates advice from checks.
func EvaluatePair(id string, fields []core.Field, direction core.Direction, selected, candidate core.Part, applies core.Applicability) (core.Check, Kind, error) {
	def, ok := rules[id]
	if !ok {
		return core.Check{RuleID: id, Status: core.Unknown}, "", fmt.Errorf("unknown geometry rule %q", id)
	}
	check, err := core.EvaluatePair(def.rule, fields, direction, selected, candidate, applies)
	return check, def.kind, err
}

type arguments []any

func (a arguments) n(i int) float64    { return number(reflect.ValueOf(a[i])) }
func (a arguments) b(i int) bool       { return reflect.ValueOf(a[i]).Bool() }
func (a arguments) s(i int) string     { return reflect.ValueOf(a[i]).String() }
func (a arguments) ns(i int) []float64 { return list(reflect.ValueOf(a[i]), number) }
func (a arguments) ss(i int) []string  { return list(reflect.ValueOf(a[i]), reflect.Value.String) }
func (a arguments) sss(i int) [][]string {
	return list(reflect.ValueOf(a[i]), func(v reflect.Value) []string {
		return list(v, reflect.Value.String)
	})
}

func list[T any](v reflect.Value, convert func(reflect.Value) T) []T {
	values := make([]T, v.Len())
	for i := range values {
		values[i] = convert(unbox(v.Index(i)))
	}
	return values
}

func unbox(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Interface {
		v = v.Elem()
	}
	return v
}

// The core validates numeric fields before the formula runs.
func number(v reflect.Value) float64 {
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(v.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(v.Uint())
	default:
		return v.Float()
	}
}

func rule(id, reason string, kind Kind, types string, formula func(arguments) (core.Status, error)) definition {
	return definition{kind: kind, rule: core.Rule{
		ID: id, Reason: reason, Required: kind == Required, Types: strings.Fields(types),
		Formula: func(values []any) (core.Status, error) { return formula(values) },
	}}
}

func testRule(id, reason string, kind Kind, types string, formula func(arguments) bool) definition {
	return rule(id, reason, kind, types, func(a arguments) (core.Status, error) {
		return outcome(formula(a)), nil
	})
}

func limitRule(id, reason string) definition {
	return testRule(id, reason, Required, "n n", func(a arguments) bool { return a.n(1) <= a.n(0) })
}

func outcome(pass bool) core.Status {
	if pass {
		return core.Pass
	}
	return core.Conflict
}

func membership[T comparable](value T, list []T, complete bool) core.Status {
	if slices.Contains(list, value) {
		return core.Pass
	}
	if complete {
		return core.Conflict
	}
	return core.Unknown
}

func containsAll[T comparable](available, required []T) bool {
	for _, value := range required {
		if !slices.Contains(available, value) {
			return false
		}
	}
	return true
}

func intersects[T comparable](left, right []T) bool {
	for _, value := range left {
		if slices.Contains(right, value) {
			return true
		}
	}
	return false
}

func summaryRule(id, dependencies string) definition {
	ids := strings.Fields(dependencies)
	return rule(id, id, Summary, "r", func(a arguments) (core.Status, error) {
		results := a[0].(core.Results)
		checks := make([]core.Check, len(ids))
		for i, dependency := range ids {
			checks[i] = core.Check{RuleID: dependency, Required: true, Status: results.Lookup(dependency)}
		}
		return core.Summarize(checks).Status, nil
	})
}
