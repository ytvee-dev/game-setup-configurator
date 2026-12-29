package service

import (
	"testing"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/query"
)

func TestCheckFixtureUsesResolvedLines(t *testing.T) {
	products := map[string]query.Product{
		"C1": {SKU: "C1", Category: "cpu", CanMarkOwned: true},
		"R1": {SKU: "R1", Category: "memory", CanMarkOwned: true},
	}
	cpu := Line{ID: "cpu", SKU: "C1", Quantity: 1, Owned: true}
	memory := Line{ID: "memory", SKU: "R1", Quantity: 2, Owned: true}
	checker := func(_ Needs, lines []ResolvedLine) ([]Check, []Recommendation) {
		cpuPresent := false
		for _, line := range lines {
			if line.Product != nil && line.Product.Category == "cpu" {
				cpuPresent = true
			}
		}

		var checks []Check
		for _, line := range lines {
			if line.Product == nil || line.Product.Category != "memory" {
				continue
			}
			var state any = "pending"
			if cpuPresent {
				state = line.SKU != "R2"
			}
			slots := float64(line.Quantity * 2)
			checks = append(checks, Check{RuleID: "fixture.memory", LineIDs: []string{line.ID},
				State: state, Resources: []Resource{{ID: "slots", Required: &slots}}})
		}
		return checks, nil
	}
	lines := Resolve([]Line{cpu, memory}, products)
	build, err := Calculate(Build{Lines: lines}, checker)
	if err != nil {
		t.Fatal(err)
	}
	if len(build.Checks) != 1 || build.Checks[0].State != true || *build.Checks[0].Resources[0].Required != 4 ||
		build.KnownTotalKzt == nil || *build.KnownTotalKzt != 0 {
		t.Fatalf("owned kits must count toward slots and not purchase totals: %+v", build)
	}
	withoutCPU, err := Calculate(Build{Lines: lines[1:]}, checker)
	if err != nil || len(withoutCPU.Checks) != 1 || withoutCPU.Checks[0].State != "pending" {
		t.Fatalf("memory check should wait for CPU: %+v, %v", withoutCPU, err)
	}

	candidate := query.Product{SKU: "R2", Category: "memory"}
	if Compatible(candidate, lines, 1, Needs{}, checker) || Compatible(candidate, lines, -1, Needs{}, checker) {
		t.Fatal("filter must exclude a confirmed conflict for the candidate")
	}
	if !Compatible(candidate, lines[1:], 0, Needs{}, checker) {
		t.Fatal("filter must preserve a pending candidate while CPU is missing")
	}
	if lines[1].SKU != "R1" || lines[1].Quantity != 2 || !lines[1].Owned {
		t.Fatalf("search changed existing lines: %+v", lines)
	}
}
