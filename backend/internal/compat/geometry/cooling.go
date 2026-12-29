package geometry

import (
	"math"
	"reflect"
	"slices"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
)

func coolerClearance(a arguments) float64 {
	return a.n(0) - a.n(1) - a.n(2)
}

func coolerRecommendedClearance(a arguments) (core.Status, error) {
	const defaultMarginMM = 5
	margin := float64(defaultMarginMM)
	if a[3] != nil {
		margin = a.n(3)
	}
	return outcome(coolerClearance(a) >= margin), nil
}

func radiatorDimensions(a arguments) (core.Status, error) {
	space, pack := a.ns(0), a.ns(1)
	if len(space) != 3 || len(pack) != 3 {
		return core.Unknown, nil
	}
	for i, dimension := range pack {
		if dimension > space[i] {
			return core.Conflict, nil
		}
	}
	return core.Pass, nil
}

func frontRadiator(a arguments) bool {
	length, pack, base, included, gap := a.n(0), a.n(1), a.n(2), a.n(3), a.n(4)
	return length+gap+math.Max(0, pack-included) <= base
}

func radiatorIntrusion(a arguments) bool {
	base, length, pack, included, gap := a.n(0), a.n(1), a.n(2), a.n(3), a.n(5)
	intrusion := 0.0
	if a.b(4) {
		intrusion = math.Max(0, pack-included)
	}
	return length+gap+intrusion <= base
}

func optionalListPresent(value any) bool {
	v := reflect.ValueOf(value)
	return v.IsValid() && (v.Kind() != reflect.Slice || !v.IsNil())
}

func radiatorMounts(a arguments) (core.Status, error) {
	count := 0
	unknown := false
	for _, kind := range a.ss(0) {
		switch kind {
		case "customLoop":
			return core.Conflict, nil
		case "aio":
			count++
		case "air":
		default:
			unknown = true
		}
	}
	switch {
	case unknown:
		return core.Unknown, nil
	case count == 0:
		return core.NotApplicable, nil
	case !optionalListPresent(a[1]) || !optionalListPresent(a[2]) || !optionalListPresent(a[3]):
		return core.Unknown, nil
	}

	positions, sites, allowed := a.ss(1), a.ss(2), a.sss(3)
	if len(positions) != count || len(allowed) != count {
		return core.Unknown, nil
	}
	for i, position := range positions {
		if slices.Contains(positions[:i], position) || !slices.Contains(sites, position) || !slices.Contains(allowed[i], position) {
			return core.Conflict, nil
		}
	}
	return core.Pass, nil
}

func coolingSupport(a arguments) (core.Status, error) {
	if !optionalListPresent(a[2]) {
		return core.Unknown, nil
	}
	return membership(a.s(0)+":"+a.s(1), a.ss(2), a.b(3)), nil
}

func thermalAllowance(a arguments) (core.Status, error) {
	if !a.b(2) || a[0] == nil || a[1] == nil {
		return core.Unknown, nil
	}
	return outcome(a.n(0) <= a.n(1)), nil
}

func boxedCooler(a arguments) (core.Status, error) {
	if !a.b(1) {
		return core.NotApplicable, nil
	}
	if a[0] == nil {
		return core.Unknown, nil
	}
	return outcome(a.b(0)), nil
}

func temperatureTest(a arguments) (core.Status, error) {
	if !a.b(2) || a[0] == nil || a[1] == nil {
		return core.Unknown, nil
	}
	return outcome(a.n(1) <= a.n(0)), nil
}

func disjointVolumes(a arguments) (core.Status, error) {
	obstacle, part := a.ns(0), a.ns(1)
	if len(obstacle) != 6 || len(part) != 6 {
		return core.Unknown, nil
	}
	for axis := range 3 {
		if obstacle[axis] >= obstacle[axis+3] || part[axis] >= part[axis+3] {
			return core.Unknown, nil
		}
	}
	for axis := range 3 {
		if part[axis+3] <= obstacle[axis] || obstacle[axis+3] <= part[axis] {
			return core.Pass, nil
		}
	}
	return core.Conflict, nil
}

// FanLift returns a confirmed lift in millimeters, including zero when the
// occupied DIMM lies outside the fan footprint.
func FanLift(overlap bool, moduleHeight, clearance *float64) (float64, bool) {
	if !overlap {
		return 0, true
	}
	if moduleHeight == nil || clearance == nil ||
		!validDimension(*moduleHeight) || !validDimension(*clearance) {
		return 0, false
	}
	return math.Max(0, *moduleHeight-*clearance), true
}

func validDimension(value float64) bool {
	return value >= 0 && !math.IsInf(value, 0)
}

func optionalNumber(a arguments, i int) *float64 {
	if a[i] == nil {
		return nil
	}
	value := a.n(i)
	return &value
}

func liftOutcome(lift float64, known bool, maxLift *float64) core.Status {
	switch {
	case !known:
		return core.Unknown
	case lift == 0:
		return core.Pass
	case maxLift == nil:
		return core.Unknown
	default:
		return outcome(lift <= *maxLift)
	}
}

func ramFan(a arguments) (core.Status, error) {
	lift, known := FanLift(a.b(3), optionalNumber(a, 0), optionalNumber(a, 1))
	return liftOutcome(lift, known, optionalNumber(a, 2)), nil
}

func coolerWithRAM(a arguments) (core.Status, error) {
	limit, height, gap := a.n(0), a.n(1), a.n(6)
	if height+gap > limit {
		return core.Conflict, nil
	}
	lift, known := FanLift(a.b(5), optionalNumber(a, 2), optionalNumber(a, 3))
	if known && height+lift+gap > limit {
		return core.Conflict, nil
	}
	return liftOutcome(lift, known, optionalNumber(a, 4)), nil
}
