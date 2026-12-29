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

func powerLimits(a arguments) (core.Status, error) {
	loads, limits := list(reflect.ValueOf(a[0]), number), list(reflect.ValueOf(a[1]), number)
	if !a.b(2) || len(loads) == 0 || len(loads) != len(limits) {
		return core.Unknown, nil
	}
	for i, load := range loads {
		if load > limits[i] {
			return core.Conflict, nil
		}
	}
	return core.Pass, nil
}

func controllerLimit(a arguments) (core.Status, error) {
	if a.n(1) < 1 || math.Trunc(a.n(1)) != a.n(1) {
		return core.Unknown, nil
	}
	rank, _, _ := strings.Cut(a.s(2), "x")
	key := strconv.FormatFloat(a.n(1), 'f', -1, 64) + "x" + rank
	modes := reflect.ValueOf(a[0])
	entry := unbox(modes.MapIndex(reflect.ValueOf(key).Convert(modes.Type().Key())))
	if !entry.IsValid() {
		return core.Unknown, nil
	}
	limit := number(entry)
	if math.IsNaN(limit) || math.IsInf(limit, 0) || limit <= 0 {
		return core.Unknown, fmt.Errorf("invalid controller limit for %q", key)
	}
	return outcome(a.n(3) <= min(limit, a.n(4))), nil
}

func channelBalance(a arguments) (core.Status, error) {
	channels := list(reflect.ValueOf(a[1]), number)
	if len(channels) == 0 || float64(len(channels)) != a.n(0) {
		return core.Unknown, nil
	}
	return outcome(channels[0] > 0 && !slices.ContainsFunc(channels, func(v float64) bool { return v != channels[0] })), nil
}

func matchSPD(a arguments) (core.Status, error) {
	spd := list(reflect.ValueOf(a[1]), func(v reflect.Value) []string { return list(v, reflect.Value.String) })
	return spdStatus(a.ss(0), spd, a.ss(2), a.n(3), a.b(4)), nil
}

func spdStatus(board []string, spd [][]string, cpu []string, count float64, complete bool) core.Status {
	if count < 1 || float64(len(spd)) != count || len(board) == 0 || len(cpu) == 0 || slices.ContainsFunc(spd, func(module []string) bool { return len(module) == 0 }) {
		return core.Unknown
	}
	for _, profile := range board {
		if slices.Contains(cpu, profile) && !slices.ContainsFunc(spd, func(module []string) bool { return !slices.Contains(module, profile) }) {
			return core.Pass
		}
	}
	if complete {
		return core.Conflict
	}
	return core.Unknown
}

func systemECC(a arguments) (core.Status, error) {
	if !a.b(1) {
		return core.Pass, nil
	}
	unknown := false
	for _, i := range []int{0, 2, 3} {
		if a[i] == nil {
			unknown = true
			continue
		}
		if !a.b(i) {
			return core.Conflict, nil
		}
	}
	if unknown {
		return core.Unknown, nil
	}
	return core.Pass, nil
}

func dimmCapacity(a arguments) (core.Status, error) {
	capacities := list(reflect.ValueOf(a[1]), number)
	if len(capacities) == 0 || float64(len(capacities)) != a.n(2) {
		return core.Unknown, nil
	}
	limit := a.n(0)
	return outcome(!slices.ContainsFunc(capacities, func(capacity float64) bool { return capacity > limit })), nil
}
