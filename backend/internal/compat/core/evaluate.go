package core

import (
	"fmt"
	"math"
	"reflect"
	"strings"
)

// Status is the result of a rule for a single layout.
type Status string

const (
	Pass          Status = "pass"
	Conflict      Status = "conflict"
	Unknown       Status = "unknown"
	Pending       Status = "pending"
	NotApplicable Status = "not_applicable"
)

type Applicability uint8

const (
	Undetermined Applicability = iota
	Applicable
	Inapplicable
)

// Rule uses a native Go formula. Types use the symbols n, s, b, map and r
// from the rules registry. Suffixes [] and ? denote arrays and optional values.
type Rule struct {
	ID       string
	Reason   string
	Required bool
	Types    []string
	Formula  func(args []any) (Status, error)
}

// Results stores rule outcomes for one layout by base ID. An absent result
// remains unknown, even when the referenced rule is normally inapplicable.
type Results map[string]Status

func (results Results) Lookup(id string) Status {
	status := results[id]
	if priority(status) == 0 && status != NotApplicable {
		return Unknown
	}
	return status
}

// Evaluate applies the precedence of the registry. Insufficient data returns
// Unknown without error. Invalid inputs and formula failures return an error
// alongside Unknown so callers can distinguish internal failures.
func Evaluate(rule Rule, applies Applicability, ready bool, args []any) (Status, error) {
	switch applies {
	case Inapplicable:
		return NotApplicable, nil
	case Applicable, Undetermined:
	default:
		return Unknown, fmt.Errorf("rule %q: invalid applicability %d", rule.ID, applies)
	}
	if !ready {
		return Pending, nil
	}
	if applies == Undetermined {
		return Unknown, nil
	}
	if rule.Formula == nil || len(args) != len(rule.Types) {
		return Unknown, fmt.Errorf("rule %q: missing formula or wrong argument count", rule.ID)
	}

	missing := false
	for i, kind := range rule.Types {
		if !validType(kind) {
			return Unknown, fmt.Errorf("rule %q: invalid argument type %q", rule.ID, kind)
		}
		switch validate(reflect.ValueOf(args[i]), kind) {
		case invalidValue:
			return Unknown, fmt.Errorf("rule %q: argument %d does not match %s", rule.ID, i+1, kind)
		case missingValue:
			missing = true
		}
	}
	if missing {
		return Unknown, nil
	}

	result, err := rule.Formula(args)
	if err != nil {
		return Unknown, fmt.Errorf("rule %q: %w", rule.ID, err)
	}
	if priority(result) == 0 && result != NotApplicable {
		return Unknown, fmt.Errorf("rule %q: invalid result %q", rule.ID, result)
	}
	return result, nil
}

func validType(kind string) bool {
	kind = strings.TrimSuffix(kind, "?")
	for strings.HasSuffix(kind, "[]") {
		kind = strings.TrimSuffix(kind, "[]")
	}
	switch kind {
	case "n", "s", "b", "map", "r":
		return true
	default:
		return false
	}
}

type validation uint8

const (
	validValue validation = iota
	missingValue
	invalidValue
)

func validate(value reflect.Value, kind string) validation {
	for value.Kind() == reflect.Interface {
		value = value.Elem()
	}

	switch value.Kind() {
	case reflect.Map, reflect.Slice:
		if value.IsNil() {
			value = reflect.Value{}
		}
	}

	required := strings.TrimSuffix(kind, "?")
	if !value.IsValid() {
		if kind != required {
			return validValue
		}
		return missingValue
	}
	if element, array := strings.CutSuffix(required, "[]"); array {
		if value.Kind() != reflect.Slice && value.Kind() != reflect.Array {
			return invalidValue
		}
		result := validValue
		for i := 0; i < value.Len(); i++ {
			result = max(result, validate(value.Index(i), element))
			if result == invalidValue {
				break
			}
		}
		return result
	}
	if matches(value, required) {
		return validValue
	}
	return invalidValue
}

func matches(value reflect.Value, kind string) bool {
	switch kind {
	case "n":
		switch value.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			return value.Int() >= 0
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			return true
		case reflect.Float32, reflect.Float64:
			number := value.Float()
			return number >= 0 && !math.IsInf(number, 0)
		}
	case "s":
		return value.Kind() == reflect.String && strings.TrimSpace(value.String()) != ""
	case "b":
		return value.Kind() == reflect.Bool
	case "map":
		return value.Kind() == reflect.Map && value.Type().Key().Kind() == reflect.String
	case "r":
		return value.Type() == reflect.TypeFor[Results]()
	}
	return false
}
