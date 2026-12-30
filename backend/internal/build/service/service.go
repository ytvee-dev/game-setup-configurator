// Package service coordinates manual composition on one published catalog view.
package service

import (
	"errors"
	"slices"
	"strings"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/build/actions"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/build/pricing"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/query"
)

const maxSafeInteger = 1<<53 - 1

type Needs struct {
	Goal        *string   `json:"goal"`
	BudgetKzt   *int64    `json:"budgetKzt"`
	Games       []string  `json:"games"`
	Resolution  *string   `json:"resolution"`
	TargetFPS   *int64    `json:"targetFps"`
	WiFi        *WiFiNeed `json:"wifi"`
	USB         []USBNeed `json:"usb"`
	Peripherals []string  `json:"peripherals"`
	Notes       *string   `json:"notes"`
}

type WiFiNeed struct {
	Minimum        *string `json:"minimum"`
	IntegratedOnly bool    `json:"integratedOnly"`
}

type USBNeed struct {
	Connector   string `json:"connector"`
	MinimumMbps int64  `json:"minimumMbps"`
	Location    string `json:"location"`
	Count       int64  `json:"count"`
	Free        bool   `json:"free"`
}

type Line struct {
	ID       string `json:"lineId"`
	SKU      string `json:"sku"`
	Quantity int64  `json:"quantity"`
	Owned    bool   `json:"owned"`
}

func ValidateLines(lines []Line) error {
	ids := make(map[string]bool, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line.ID) == "" || strings.TrimSpace(line.SKU) == "" || ids[line.ID] {
			return actions.ErrInvalidLine
		}
		if line.Quantity < 1 || line.Quantity > maxSafeInteger {
			return actions.ErrInvalidQuantity
		}
		ids[line.ID] = true
	}
	return nil
}

type ResolvedLine struct {
	Line
	Product *query.Product `json:"product"`
}

type Check struct {
	RuleID     string     `json:"ruleId"`
	LineIDs    []string   `json:"lineIds"`
	State      any        `json:"state"`
	Reason     *string    `json:"reason"`
	Remedy     *string    `json:"remedy"`
	Resources  []Resource `json:"resources"`
	Conditions []string   `json:"conditions"`
}

type Resource struct {
	ID        string   `json:"id"`
	Required  *float64 `json:"required"`
	Available *float64 `json:"available"`
}

type Recommendation struct {
	RuleID string `json:"ruleId"`
	Text   string `json:"text"`
}

// Checker evaluates resolved lines without mutating the composition.
type Checker func(Needs, []ResolvedLine) ([]Check, []Recommendation)

type Build struct {
	Revision        int64            `json:"revision"`
	CatalogVersion  string           `json:"catalogVersion"`
	CityID          *string          `json:"cityId"`
	Needs           Needs            `json:"needs"`
	Lines           []ResolvedLine   `json:"lines"`
	Checks          []Check          `json:"checks"`
	Recommendations []Recommendation `json:"recommendations"`
	Completed       bool             `json:"completed"`
	pricing.Totals
}

func Resolve(lines []Line, products map[string]query.Product) []ResolvedLine {
	result := make([]ResolvedLine, 0, len(lines))
	for _, line := range lines {
		resolved := ResolvedLine{Line: line}
		if product, found := products[line.SKU]; found {
			resolved.Product = &product
		}
		result = append(result, resolved)
	}
	return result
}

func Edit(lines []Line, action actions.Action, products map[string]query.Product, newID func() string) ([]Line, error) {
	if action.Quantity > maxSafeInteger {
		return nil, actions.ErrInvalidQuantity
	}
	input := make([]actions.Line, 0, len(lines))
	for _, line := range lines {
		input = append(input, actions.Line{ID: line.ID, SKU: line.SKU, Quantity: line.Quantity,
			Owned: line.Owned, Category: products[line.SKU].Category})
	}
	updated, err := actions.Apply(input, action, func(sku string) (actions.Selection, bool) {
		product, found := products[sku]
		return actions.Selection{Category: product.Category, Selectable: product.Selectable,
			CanMarkOwned: product.CanMarkOwned}, found
	}, newID)
	if err != nil {
		return nil, err
	}
	result := make([]Line, 0, len(updated))
	for _, line := range updated {
		result = append(result, Line{ID: line.ID, SKU: line.SKU, Quantity: line.Quantity, Owned: line.Owned})
	}
	return result, nil
}

func SetOwned(lines []Line, lineID string, owned bool, products map[string]query.Product) ([]Line, error) {
	index := slices.IndexFunc(lines, func(line Line) bool { return line.ID == lineID })
	if index < 0 {
		return nil, actions.ErrLineNotFound
	}
	line := lines[index]
	updated, err := pricing.SetOwned(pricingLine(line, products[line.SKU]), owned)
	if err != nil {
		return nil, err
	}
	result := slices.Clone(lines)
	result[index].Owned = updated.Owned
	return result, nil
}

func Calculate(build Build, checker Checker) (Build, error) {
	// Normalize old saved builds as well as edits. A purchased and an owned
	// kit must remain independently editable even when their SKU matches.
	type key struct {
		sku   string
		owned bool
	}
	positions := make(map[key]int)
	rows := make([]ResolvedLine, 0, len(build.Lines))
	for _, line := range build.Lines {
		if line.Quantity < 1 || line.Quantity > maxSafeInteger {
			return Build{}, actions.ErrInvalidQuantity
		}
		if line.Product != nil && (line.Product.Category == "memory" || line.Product.Category == "storage") {
			k := key{line.SKU, line.Owned}
			if pos, ok := positions[k]; ok {
				if rows[pos].Quantity > maxSafeInteger-line.Quantity {
					return Build{}, actions.ErrInvalidQuantity
				}
				rows[pos].Quantity += line.Quantity
				continue
			}
			positions[k] = len(rows)
		}
		rows = append(rows, line)
	}
	build.Lines = rows
	priced := make([]pricing.Line, 0, len(build.Lines))
	for _, line := range build.Lines {
		var product query.Product
		if line.Product != nil {
			product = *line.Product
		}
		priced = append(priced, pricingLine(line.Line, product))
	}
	totals, err := pricing.Calculate(priced, build.Needs.BudgetKzt)
	if err != nil {
		return Build{}, err
	}
	build.Totals = totals
	if build.Needs.Games == nil {
		build.Needs.Games = []string{}
	}
	if build.Needs.USB == nil {
		build.Needs.USB = []USBNeed{}
	}
	if build.Needs.Peripherals == nil {
		build.Needs.Peripherals = []string{}
	}
	build.Completed = hasBaseComponents(build.Lines)
	if checker != nil {
		build.Checks, build.Recommendations = checker(build.Needs, build.Lines)
	}
	build.Checks = append([]Check{}, build.Checks...)
	build.Recommendations = append([]Recommendation{}, build.Recommendations...)
	return build, nil
}

func pricingLine(line Line, product query.Product) pricing.Line {
	return pricing.Line{Owned: line.Owned, Quantity: line.Quantity, Offer: pricing.Offer{
		Selectable: product.Selectable, CanMarkOwned: product.CanMarkOwned, PriceKzt: product.PriceKzt,
	}}
}

// T008 replaces the base category check with mandatory function coverage.
func hasBaseComponents(lines []ResolvedLine) bool {
	present := make(map[string]bool)
	for _, line := range lines {
		if line.Product != nil {
			present[line.Product.Category] = true
		}
	}
	for _, category := range query.BaseCategories() {
		if !present[category] {
			return false
		}
	}
	return true
}

var ErrWrongSearchCategory = errors.New("replacement search category does not match the selected product")

func SearchLine(lines []ResolvedLine, id, category string) (int, error) {
	if id == "" {
		return -1, nil
	}
	pos := slices.IndexFunc(lines, func(line ResolvedLine) bool { return line.ID == id })
	if pos < 0 {
		return -1, actions.ErrLineNotFound
	}
	if lines[pos].Product != nil && lines[pos].Product.Category != category {
		return -1, ErrWrongSearchCategory
	}
	return pos, nil
}

func Compatible(product query.Product, lines []ResolvedLine, pos int, needs Needs, checker Checker) bool {
	if checker == nil {
		return true
	}
	candidate := ResolvedLine{Line: Line{ID: "candidate", SKU: product.SKU, Quantity: 1}, Product: &product}
	next := slices.Clone(lines)
	if pos >= 0 {
		candidate.Line = next[pos].Line
		candidate.SKU = product.SKU
		next[pos] = candidate
	} else {
		for slices.ContainsFunc(lines, func(line ResolvedLine) bool { return line.ID == candidate.ID }) {
			candidate.ID += "-"
		}
		next = append(next, candidate)
	}
	checks, _ := checker(needs, next)
	return !slices.ContainsFunc(checks, func(check Check) bool {
		state, confirmed := check.State.(bool)
		return confirmed && !state && slices.Contains(check.LineIDs, candidate.ID)
	})
}
