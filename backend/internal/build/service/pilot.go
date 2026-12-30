package service

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/geometry"
)

var coolerSize = regexp.MustCompile(`^[0-9]+×[0-9]+×([0-9]+) *mm\(L×W×H\)$`)

// PilotChecks only reports proven conflicts. Missing evidence is not a pass.
func PilotChecks(_ Needs, lines []ResolvedLine) ([]Check, []Recommendation) {
	parts := make(map[string]ResolvedLine)
	for _, line := range lines {
		p := line.Product
		if p != nil && p.EstimateOnly && !p.ReviewRequired && len(p.Specs) > 0 {
			parts[p.Category] = line
		}
	}
	checks, advice := componentChecks(lines)
	chassis, ok := parts["case"]
	if !ok {
		return checks, advice
	}
	specs := chassis.Product.Specs

	conflict := func(part ResolvedLine, rule, reason, remedy string, args ...any) {
		status, _, err := geometry.Evaluate(rule, core.Applicable, true, args...)
		if err == nil && status == core.Conflict {
			checks = append(checks, Check{RuleID: rule, LineIDs: []string{chassis.ID, part.ID}, State: false,
				Reason: &reason, Remedy: &remedy, Resources: []Resource{}, Conditions: []string{}})
		}
	}
	if board, ok := parts["motherboard"]; ok {
		form := board.Product.Specs["PCB Form Factor"]
		formats := strings.Fields(strings.NewReplacer("/", " ", "M-ATX", "mATX").Replace(specs["Motherboard Support"]))
		if form != "" && len(formats) > 0 {
			conflict(board, "03.1", "Корпус не поддерживает формат платы "+form+".", "Выберите корпус с поддержкой "+form+" или другую плату.", formats, form)
		}
	}
	if cooler, ok := parts["cooling"]; ok {
		limit, mm := strings.CutSuffix(specs["CPU Cooler Height Limit"], "mm")
		size := coolerSize.FindStringSubmatch(cooler.Product.Specs["Product Dimensions"])
		if mm && size != nil {
			available, err := strconv.Atoi(limit)
			height, heightErr := strconv.Atoi(size[1])
			if err == nil && heightErr == nil && available > 0 && height > 0 {
				conflict(cooler, "07.1", fmt.Sprintf("Высота кулера %d мм, в корпусе доступно %d мм.", height, available),
					"Выберите кулер ниже или более просторный корпус.", available, 0, 0, height)
			}
		}
	}
	return checks, advice
}
