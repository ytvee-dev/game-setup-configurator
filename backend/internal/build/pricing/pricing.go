// Package pricing calculates purchase totals from lines resolved on one catalog snapshot.
package pricing

import "errors"

const maxSafeJSONInteger = 1<<53 - 1

var (
	ErrNotAvailable    = errors.New("purchase availability is not confirmed")
	ErrCannotMarkOwned = errors.New("model is not eligible for ownership")
	ErrInvalidQuantity = errors.New("quantity must be positive")
	ErrInvalidPrice    = errors.New("price is outside the supported KZT range")
	ErrInvalidBudget   = errors.New("budget is outside the supported KZT range")
	ErrTotalOverflow   = errors.New("purchase total exceeds the supported KZT range")
)

// Offer contains the current catalog facts for the selected city.
// A missing model has both eligibility flags unset and no price.
type Offer struct {
	Selectable   bool
	CanMarkOwned bool
	PriceKzt     *int64
}

// Line is the pricing input for one selected row. Quantity counts products,
// including whole kits. Rows with the same SKU can have different ownership.
type Line struct {
	Quantity int64
	Owned    bool
	Offer    Offer
}

type Totals struct {
	KnownTotalKzt   *int64 `json:"knownTotalKzt"`
	IncompletePrice bool   `json:"incompletePrice"`
	OverBudgetKzt   *int64 `json:"overBudgetKzt"`
}

// SetOwned changes the entire row's ownership using current catalog facts.
// A rejected change returns the original row unchanged.
func SetOwned(line Line, owned bool) (Line, error) {
	if owned == line.Owned {
		return line, nil
	}
	if owned && !line.Offer.CanMarkOwned {
		return line, ErrCannotMarkOwned
	}
	if !owned && !line.Offer.Selectable {
		return line, ErrNotAvailable
	}
	line.Owned = owned
	return line, nil
}

// Calculate returns the known purchase subtotal and, when complete, the budget excess.
func Calculate(lines []Line, budgetKzt *int64) (Totals, error) {
	if budgetKzt != nil && !validAmount(*budgetKzt) {
		return Totals{}, ErrInvalidBudget
	}

	var totals Totals
	var knownTotal int64
	hasPricedPurchase := false
	for _, line := range lines {
		if line.Quantity < 1 {
			return Totals{}, ErrInvalidQuantity
		}
		if line.Owned {
			continue
		}
		if !line.Offer.Selectable || line.Offer.PriceKzt == nil {
			totals.IncompletePrice = true
			continue
		}

		unitPrice := *line.Offer.PriceKzt
		if !validAmount(unitPrice) {
			return Totals{}, ErrInvalidPrice
		}
		if unitPrice > (maxSafeJSONInteger-knownTotal)/line.Quantity {
			return Totals{}, ErrTotalOverflow
		}
		knownTotal += unitPrice * line.Quantity
		hasPricedPurchase = true
	}

	if hasPricedPurchase || (len(lines) > 0 && !totals.IncompletePrice) {
		totals.KnownTotalKzt = &knownTotal
		if !totals.IncompletePrice && budgetKzt != nil {
			excess := max(0, knownTotal-*budgetKzt)
			totals.OverBudgetKzt = &excess
		}
	}
	return totals, nil
}

func validAmount(amount int64) bool {
	return amount >= 0 && amount <= maxSafeJSONInteger
}
