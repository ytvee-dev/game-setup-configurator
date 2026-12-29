package geometry

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
)

var rules = map[string]definition{
	"01.1":  rule("01.1", "gpu_length", Required, "n? map? n s? n n", gpuLength),
	"01.2":  testRule("01.2", "gpu_slots", Required, "n n", func(a arguments) bool { return a.n(0) >= math.Ceil(a.n(1)) }),
	"01.3":  testRule("01.3", "gpu_bracket", Required, "s[] s[]", func(a arguments) bool { return intersects(a.ss(0), a.ss(1)) }),
	"01.4":  rule("01.4", "gpu_length", Advisory, "n? map? n s? n n?", gpuRecommendedLength),
	"01.5":  testRule("01.5", "gpu_side_panel", Required, "n n n n", func(a arguments) bool { return a.n(1)+a.n(2)+a.n(3) <= a.n(0) }),
	"01.6":  limitRule("01.6", "gpu_thickness"),
	"01.7":  testRule("01.7", "gpu_air_intake", Mounting, "n n b", func(a arguments) bool { return a.b(2) && a.n(0) >= a.n(1) }),
	"01.8":  testRule("01.8", "gpu_vertical_mount", Required, "s[] n s n b", verticalMount),
	"01.9":  rule("01.9", "gpu_installation", Mounting, "b b b b?", gpuSupport),
	"01.10": testRule("01.10", "gpu_length", Required, "n n n n", func(a arguments) bool { return a.n(1)+a.n(2)+a.n(3) <= a.n(0) }),
	"01.11": rule("01.11", "case_partition", Required, "s[] s[] b", partition),
	"01.12": limitRule("01.12", "gpu_height"),
	"02.1":  summaryRule("02.1", "03.1 03.3 03.7 07.1 07.2 07.3 23.1 23.2 23.3 23.4 27.1 27.2 27.3 27.4"),
	"02.2":  rule("02.2", "case_airflow_test", AfterAssembly, "b b s s[] b", airflowTest),
	"03.1":  testRule("03.1", "board_format", Required, "s[] s", boardFormat),
	"03.3":  limitRule("03.3", "board_width"),
	"03.8":  rule("03.8", "board_standoffs", Mounting, "s[] b s[] s[] b", standoffs),
	"03.10": testRule("03.10", "front_panel_routing", Mounting, "s[] s[]", func(a arguments) bool { return containsAll(a.ss(1), a.ss(0)) }),
	"04.1":  summaryRule("04.1", "03.1 03.3 03.7 07.1 07.2 07.3 34.1 34.2 34.3 34.4 34.5 34.6 47.1"),
	"05.1":  testRule("05.1", "ssd_bays", Required, "n s[]", ssdBays),
	"05.2":  testRule("05.2", "sata_data_routing", Mounting, "n n b", func(a arguments) bool { return a.b(2) && a.n(0) <= a.n(1) }),
	"06.1":  testRule("06.1", "psu_format", Required, "s[] s", func(a arguments) bool { return slices.Contains(a.ss(0), a.s(1)) }),
	"06.2":  limitRule("06.2", "psu_length"),
	"06.3":  testRule("06.3", "psu_cable_room", Mounting, "n n n", func(a arguments) bool { return a.n(1)+a.n(2) <= a.n(0) }),
	"06.4":  testRule("06.4", "psu_airflow", Mounting, "s[] s[] b b s", psuAirflow),
	"07.1":  testRule("07.1", "cooler_clearance", Required, "n n n n", func(a arguments) bool { return coolerClearance(a) >= a.n(3) }),
	"07.2":  testRule("07.2", "radiator_class", Required, "n[] n", func(a arguments) bool { return slices.Contains(a.ns(0), a.n(1)) }),
	"07.3":  rule("07.3", "radiator_dimensions", Required, "n[] n[]", radiatorDimensions),
	"07.4":  rule("07.4", "cooler_clearance", Advisory, "n n n n?", coolerRecommendedClearance),
	"07.5":  testRule("07.5", "pump_orientation", Mounting, "s s[]", func(a arguments) bool { return slices.Contains(a.ss(1), a.s(0)) }),
	"07.6":  limitRule("07.6", "radiator_dimensions"),
	"17.1":  testRule("17.1", "gpu_length", Required, "n n n n n", frontRadiator),
	"27.1":  testRule("27.1", "cooler_socket", Required, "s s[]", func(a arguments) bool { return slices.Contains(a.ss(1), a.s(0)) }),
	"27.2":  rule("27.2", "cpu_cooling_support", Required, "s s s[]? b", coolingSupport),
	"27.3":  rule("27.3", "cpu_cooling_support", Required, "n? n? b", thermalAllowance),
	"27.4":  rule("27.4", "boxed_cooler", Required, "b? b", boxedCooler),
	"27.5":  rule("27.5", "cpu_temperature_test", AfterAssembly, "n? n? b", temperatureTest),
	"37.1":  testRule("37.1", "cooler_backplate", Required, "s[] s[]", func(a arguments) bool { return intersects(a.ss(0), a.ss(1)) }),
	"37.5":  rule("37.5", "component_intersection", Required, "n[] n[]", disjointVolumes),
	"47.1":  rule("47.1", "ram_fan_lift", Required, "n? n? n? b", ramFan),
	"57.1":  summaryRule("57.1", "05.1 07.1 07.2 07.3 35.1 35.2 35.3 35.4 35.5 37.1 37.2 37.3 37.5 37.6"),
	"М01":   rule("М01", "gpu_length", Required, "n? map? n s? n n", gpuLength),
	"М01а":  testRule("М01а", "gpu_envelope", Required, "n n n n", func(a arguments) bool { return a.n(2) <= a.n(0) && a.n(3) <= a.n(1) }),
	"М02":   testRule("М02", "gpu_length", Required, "n n n n b n", radiatorIntrusion),
	"М02б":  rule("М02б", "radiator_mounts", Required, "s[] s[]? s[]? s[][]?", radiatorMounts),
	"М02в":  testRule("М02в", "hose_routing", Required, "n n b", func(a arguments) bool { return a.b(2) && a.n(1) <= a.n(0) }),
	"М03":   rule("М03", "cooler_clearance", Required, "n n n? n? n? b n", coolerWithRAM),
	"М03б":  limitRule("М03б", "water_block_height"),
}

func gpuLength(a arguments) (core.Status, error) {
	return gpuFit(a, a.n(5))
}

func gpuRecommendedLength(a arguments) (core.Status, error) {
	const defaultMarginMM = 10
	margin := float64(defaultMarginMM)
	if a[5] != nil {
		margin = a.n(5)
	}
	return gpuFit(a, margin)
}

func gpuFit(a arguments, gap float64) (core.Status, error) {
	limits := reflect.ValueOf(a[1])
	var limit any = a[0]
	if limits.IsValid() && !limits.IsNil() {
		if a[3] == nil {
			return core.Unknown, nil
		}
		key := reflect.ValueOf(a.s(3)).Convert(limits.Type().Key())
		entry := unbox(limits.MapIndex(key))
		if !entry.IsValid() {
			return core.Unknown, nil
		}
		switch entry.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
			reflect.Float32, reflect.Float64:
			limit = entry.Interface()
		default:
			return core.Unknown, fmt.Errorf("invalid GPU length limit for %s", a.s(3))
		}
	}
	if limit == nil {
		return core.Unknown, nil
	}
	maxLength := number(reflect.ValueOf(limit))
	if maxLength < 0 || math.IsNaN(maxLength) || math.IsInf(maxLength, 0) {
		return core.Unknown, fmt.Errorf("invalid GPU length limit: %v", limit)
	}
	return outcome(a.n(2)+gap <= maxLength-a.n(4)), nil
}

func verticalMount(a arguments) bool {
	return slices.Contains(a.ss(0), a.s(2)) && a.n(1) >= a.n(3) && a.b(4)
}

func gpuSupport(a arguments) (core.Status, error) {
	switch {
	case !a.b(0) || !a.b(1):
		return core.Conflict, nil
	case !a.b(2):
		return core.Pass, nil
	case a[3] == nil:
		return core.Unknown, nil
	default:
		return outcome(a.b(3)), nil
	}
}

func partition(a arguments) (core.Status, error) {
	if intersects(a.ss(0), a.ss(1)) {
		return core.Pass, nil
	}
	if a.b(2) {
		return core.Conflict, nil
	}
	return core.Unknown, nil
}

func airflowTest(a arguments) (core.Status, error) {
	if !a.b(0) || !a.b(1) {
		return core.Conflict, nil
	}
	return membership(a.s(2), a.ss(3), a.b(4)), nil
}

func boardFormat(a arguments) bool {
	normalize := func(format string) string {
		switch strings.ToLower(format) {
		case "micro atx", "micro-atx", "matx":
			return "mATX"
		default:
			return format
		}
	}
	format := normalize(a.s(1))
	return slices.ContainsFunc(a.ss(0), func(supported string) bool { return normalize(supported) == format })
}

func standoffs(a arguments) (core.Status, error) {
	stands, required, permitted := a.ss(0), a.ss(2), a.ss(3)
	if len(required) == 0 {
		return core.Unknown, nil
	}
	return outcome(a.b(1) && a.b(4) && containsAll(stands, required) && containsAll(permitted, stands)), nil
}

func ssdBays(a arguments) bool {
	count := 0
	for _, format := range a.ss(1) {
		if strings.TrimSuffix(strings.TrimSuffix(format, "″"), "\"") == "2.5" {
			count++
		}
	}
	return float64(count) <= a.n(0)
}

func psuAirflow(a arguments) bool {
	position := a.s(4)
	return slices.Contains(a.ss(0), position) && slices.Contains(a.ss(1), position) && a.b(2) && a.b(3)
}
