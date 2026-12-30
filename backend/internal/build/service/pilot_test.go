package service

import (
	"strings"
	"testing"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/query"
)

func TestPilotChecks(t *testing.T) {
	part := func(category string, specs map[string]string) ResolvedLine {
		return ResolvedLine{Line: Line{ID: category}, Product: &query.Product{Category: category, EstimateOnly: true, Specs: specs}}
	}
	chassis := part("case", map[string]string{"Motherboard Support": "Mini-ITX / M-ATX", "CPU Cooler Height Limit": "132mm"})
	board := part("motherboard", map[string]string{"PCB Form Factor": "ATX"})
	cooling := part("cooling", map[string]string{"Product Dimensions": "126×98×157 mm(L×W×H)"})
	lines := []ResolvedLine{chassis, board, cooling, {}}
	checks, _ := PilotChecks(Needs{}, lines)
	if len(checks) != 2 || checks[0].RuleID != "03.1" || checks[1].RuleID != "07.1" || checks[0].State != false || checks[1].State != false {
		t.Fatalf("expected board and cooler conflicts: %+v", checks)
	}
	board.Product.ReviewRequired = true
	cooling.Product.EstimateOnly = false
	if checks, _ := PilotChecks(Needs{}, lines); len(checks) != 0 {
		t.Fatal("unverified or non-pilot specs must not trigger conflicts")
	}
	board.Product.ReviewRequired = false
	cooling.Product.EstimateOnly = true
	board.Product.Specs["PCB Form Factor"] = "mATX"
	chassis.Product.Specs["CPU Cooler Height Limit"] = "157mm"
	if checks, _ := PilotChecks(Needs{}, lines); len(checks) != 0 {
		t.Fatal("mATX alias and equal height should fit")
	}
}

func TestMemoryKitsAndOwnership(t *testing.T) {
	products := map[string]query.Product{
		"a":  {Category: "memory", Selectable: true, PriceKzt: new(int64(100)), Title: "DDR-5 32GB/5200MHz 2x16GB Kit", Specs: map[string]string{"Capacity": "32GB"}},
		"b":  {Category: "memory", Specs: map[string]string{"Capacity": "64GB (32GBx2)", "Tested Speed (XMP)": "Up to 6000* MT/s"}},
		"mb": {Category: "motherboard", Specs: map[string]string{"Memory Qty": "4"}},
	}
	lines := []Line{{ID: "1", SKU: "a", Quantity: 1}, {ID: "2", SKU: "a", Quantity: 1}, {ID: "3", SKU: "a", Quantity: 1, Owned: true}, {ID: "4", SKU: "b", Quantity: 1, Owned: true}, {ID: "5", SKU: "mb", Quantity: 1, Owned: true}}
	build, err := Calculate(Build{Lines: Resolve(lines, products)}, PilotChecks)
	if err != nil || len(build.Lines) != 4 || build.Lines[0].ID != "1" || build.Lines[0].Quantity != 2 || !build.Lines[1].Owned || *build.KnownTotalKzt != 200 {
		t.Fatalf("kit totals: %+v %v", build, err)
	}
	if len(build.Checks) != 1 || build.Checks[0].State != false || *build.Checks[0].Resources[0].Required != 8 || *build.Checks[0].Resources[0].Available != 4 {
		t.Fatalf("slot conflict: %+v", build.Checks)
	}
	if len(build.Recommendations) != 1 || !strings.Contains(build.Recommendations[0].Text, "5200–6000") {
		t.Fatalf("speed: %+v", build.Recommendations)
	}
	checks, _ := PilotChecks(Needs{}, Resolve([]Line{lines[0], lines[1], lines[4]}, products))
	if checks[0].State != true {
		t.Fatal("four modules should fit")
	}
	for _, sku := range []string{"a", "b"} {
		products[sku] = query.Product{Category: "storage", Selectable: true, PriceKzt: new(int64(100))}
	}
	build, err = Calculate(Build{Lines: Resolve(lines[:4], products)}, PilotChecks)
	if err != nil || len(build.Lines) != 3 || build.Lines[0].Quantity != 2 || *build.KnownTotalKzt != 200 {
		t.Fatal("SSD grouping failed")
	}
}

func TestPowerEstimate(t *testing.T) {
	lines := []ResolvedLine{
		{Product: &query.Product{Category: "gpu", Specs: map[string]string{"Graphics Card Power": "180 W", "Recommended System Power": "600 W"}}},
		{Product: &query.Product{Category: "cpu", Specs: map[string]string{"Default TDP": "120W"}}},
		{Product: &query.Product{Category: "psu", Specs: map[string]string{"MAX. DC OUTPUT": "550W"}}},
	}
	_, advice := PilotChecks(Needs{}, lines)
	if len(advice) != 2 || !strings.Contains(advice[1].Text, "425 Вт") || !strings.Contains(advice[1].Text, "600 Вт") || advice[0].RuleID != "power-warning" || !strings.Contains(advice[0].Text, "550 Вт") {
		t.Fatal(advice)
	}
	lines[1].Product.Specs = nil
	_, advice = PilotChecks(Needs{}, lines)
	if len(advice) != 1 || !strings.Contains(advice[0].Text, "Недостаточно данных") {
		t.Fatal(advice)
	}
}
