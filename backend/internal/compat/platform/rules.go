package platform

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
)

type Kind string

const (
	Required  Kind = "required"
	Advisory  Kind = "advisory"
	Requested Kind = "requested"
	Summary   Kind = "summary"
)

type definition struct {
	kind Kind
	rule core.Rule
}

// Evaluate takes arguments in the canonical direction A order. A caller must
// establish applicability, including an explicit request for 12.3.
func Evaluate(id string, applies core.Applicability, ready bool, values ...any) (core.Status, Kind, error) {
	def, ok := rules[id]
	if !ok {
		return core.Unknown, "", fmt.Errorf("unknown platform rule %q", id)
	}
	status, err := core.Evaluate(def.rule, applies, ready, values)
	return status, def.kind, err
}

// EvaluatePair binds part fields in canonical order from either direction.
func EvaluatePair(id string, fields []core.Field, direction core.Direction, selected, candidate core.Part, applies core.Applicability) (core.Check, Kind, error) {
	def, ok := rules[id]
	if !ok {
		return core.Check{RuleID: id, Status: core.Unknown}, "", fmt.Errorf("unknown platform rule %q", id)
	}
	check, err := core.EvaluatePair(def.rule, fields, direction, selected, candidate, applies)
	return check, def.kind, err
}

var rules = map[string]definition{
	"12.1": boolean("12.1", "pcie_mode", Required, "s[] s[] s[] s[]", func(a arguments) bool {
		peg, slot, riser := a.ss(1), a.ss(2), a.ss(3)
		return slices.ContainsFunc(a.ss(0), func(mode string) bool {
			return slices.Contains(peg, mode) && slices.Contains(slot, mode) && slices.Contains(riser, mode)
		})
	}),
	"12.2": boolean("12.2", "pcie_bandwidth", Advisory, "n n", func(a arguments) bool { return a.n(1) >= a.n(0) }),
	"12.3": boolean("12.3", "resizable_bar", Requested, "b b b b", func(a arguments) bool { return a.b(0) && a.b(1) && !a.b(2) && a.b(3) }),
	"12.5": boolean("12.5", "pcie_lanes", Advisory, "n n", func(a arguments) bool { return a.n(0) > 0 && a.n(1) >= a.n(0) }),
	"12.6": boolean("12.6", "pcie_generation", Advisory, "n n", func(a arguments) bool { return a.n(1) >= a.n(0) }),
	"14.1": group("14.1", "12.1 13.1 24.1 24.2 24.3 34.1 34.2 34.3 34.4 34.5 34.6"),
	"23.1": boolean("23.1", "cpu_socket", Required, "s s", func(a arguments) bool {
		return strings.ReplaceAll(a.s(0), " ", "") == strings.ReplaceAll(a.s(1), " ", "")
	}),
	"23.2": rule("23.2", "cpu_board_revision", Required, "s s[] s? b?", boardSupport),
	"23.3": boolean("23.3", "cpu_power_mode", Required, "s s s[]", func(a arguments) bool {
		return slices.Contains(a.ss(2), a.s(0)+":"+a.s(1))
	}),
	"23.4": rule("23.4", "cpu_bios", Required, "s s[] s? s? s[]?", biosSupport),
	"23.5": rule("23.5", "cpu_power_limits", Required, "n[] n[] b", powerLimits),
	"23.6": rule("23.6", "platform_interfaces", Required, "s[] s[] b", func(a arguments) (core.Status, error) {
		active := a.ss(1)
		for _, port := range a.ss(0) {
			if !slices.Contains(active, port) {
				if a.b(2) {
					return core.Conflict, nil
				}
				return core.Unknown, nil
			}
		}
		return core.Pass, nil
	}),
	"24.1": boolean("24.1", "memory_generation", Required, "s[] s s[]", func(a arguments) bool {
		return slices.Contains(a.ss(0), a.s(1)) && slices.Contains(a.ss(2), a.s(1))
	}),
	"24.2": boolean("24.2", "memory_total_capacity", Required, "n n n", func(a arguments) bool { return a.n(1) <= min(a.n(0), a.n(2)) }),
	"24.3": rule("24.3", "memory_controller", Required, "map n s n n", controllerLimit),
	"24.4": rule("24.4", "memory_channel_balance", Advisory, "n n[]", channelBalance),
	"34.1": boolean("34.1", "dimm_type", Required, "s[] s", func(a arguments) bool { return slices.Contains(a.ss(0), a.s(1)) }),
	"34.2": boolean("34.2", "dimm_count", Required, "n n", func(a arguments) bool { return a.n(1) <= a.n(0) }),
	"34.3": rule("34.3", "memory_spd", Required, "s[] s[][] s[] n b", matchSPD),
	"34.4": rule("34.4", "system_ecc", Required, "b? b b? b?", systemECC),
	"34.5": rule("34.5", "dimm_capacity", Required, "n n[] n", dimmCapacity),
	"34.6": boolean("34.6", "dimm_layout", Required, "s[] n s[]", func(a arguments) bool {
		slots := a.ss(2)
		slices.Sort(slots)
		return float64(len(slots)) == a.n(1) && len(slices.Compact(slices.Clone(slots))) == len(slots) && slices.Contains(a.ss(0), strings.Join(slots, "+"))
	}),
	"34.7": boolean("34.7", "memory_qvl", Advisory, "s[] s n s b", func(a arguments) bool {
		key := strings.Join([]string{a.s(1), strconv.FormatFloat(a.n(2), 'f', -1, 64), a.s(3)}, "/")
		return a.b(4) && slices.Contains(a.ss(0), key)
	}),
	"34.8": boolean("34.8", "memory_speed_limit", Advisory, "n n", func(a arguments) bool { return a.n(1) <= a.n(0) }),
	"34.9": boolean("34.9", "memory_overclock", Advisory, "n n", func(a arguments) bool { return a.n(1) <= a.n(0) }),
	"34.10": boolean("34.10", "memory_overclock_type", Advisory, "s[] s[]", func(a arguments) bool {
		allowed := a.ss(0)
		return slices.ContainsFunc(a.ss(1), func(profile string) bool { return slices.Contains(allowed, profile) })
	}),
	"34.11": boolean("34.11", "faster_memory", Advisory, "n n", func(a arguments) bool { return a.n(0) <= a.n(1) }),
	"М05":   group("М05", "23.4 23.1 23.2 23.3 24.1 24.2 24.3 34.1 34.2 34.3 34.4 34.5 34.6"),
}

func rule(id, reason string, kind Kind, types string, formula func(arguments) (core.Status, error)) definition {
	return definition{kind: kind, rule: core.Rule{ID: id, Reason: reason, Required: kind == Required || kind == Summary, Types: strings.Fields(types), Formula: func(values []any) (core.Status, error) { return formula(values) }}}
}

func boolean(id, reason string, kind Kind, types string, formula func(arguments) bool) definition {
	return rule(id, reason, kind, types, func(a arguments) (core.Status, error) { return outcome(formula(a)), nil })
}

func group(id, dependencies string) definition {
	ids := strings.Fields(dependencies)
	return rule(id, id, Summary, "r", func(a arguments) (core.Status, error) {
		return groupStatus(a[0].(core.Results), ids), nil
	})
}

func groupStatus(results core.Results, ids []string) core.Status {
	checks := make([]core.Check, 0, len(ids))
	for _, id := range ids {
		checks = append(checks, core.Check{RuleID: id, Required: true, Status: results.Lookup(id)})
	}
	return core.Summarize(checks).Status
}

func outcome(pass bool) core.Status {
	if pass {
		return core.Pass
	}
	return core.Conflict
}

type arguments []any

func (a arguments) n(i int) float64 { return number(reflect.ValueOf(a[i])) }
func (a arguments) s(i int) string {
	v := reflect.ValueOf(a[i])
	if !v.IsValid() {
		return ""
	}
	return v.String()
}
func (a arguments) b(i int) bool {
	v := reflect.ValueOf(a[i])
	return v.IsValid() && v.Bool()
}
func (a arguments) ss(i int) []string { return list(reflect.ValueOf(a[i]), reflect.Value.String) }
func list[T any](v reflect.Value, convert func(reflect.Value) T) []T {
	if !v.IsValid() || v.Kind() == reflect.Slice && v.IsNil() {
		return nil
	}
	result := make([]T, v.Len())
	for i := range result {
		result[i] = convert(unbox(v.Index(i)))
	}
	return result
}
func unbox(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Interface {
		v = v.Elem()
	}
	return v
}
func number(v reflect.Value) float64 {
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(v.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(v.Uint())
	case reflect.Float32, reflect.Float64:
		return v.Float()
	default:
		return math.NaN()
	}
}
