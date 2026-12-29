package service

import (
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
