// Package actions applies manual composition edits to lines resolved on one catalog snapshot.
package actions

import (
	"errors"
	"slices"
	"strings"
)

type Kind string

const (
	Add         Kind = "add"
	Replace     Kind = "replace"
	Remove      Kind = "remove"
	SetQuantity Kind = "setQuantity"
)

var (
	ErrInvalidAction     = errors.New("unsupported composition action")
	ErrInvalidLine       = errors.New("invalid or duplicate line ID or invalid line SKU")
	ErrLineNotFound      = errors.New("line not found")
	ErrInvalidQuantity   = errors.New("quantity must be positive")
	ErrUnknownSKU        = errors.New("SKU is missing from the catalog")
	ErrInvalidCategory   = errors.New("invalid or mismatched product category")
	ErrStarterIncomplete = errors.New("GPU, memory and CPU are required before adding other products")
	ErrRepeatNotAllowed  = errors.New("category allows only one item")
	ErrNotAvailable      = errors.New("purchase availability is not confirmed")
	ErrCannotMarkOwned   = errors.New("model is not eligible for ownership")
)

// Line represents a selected item. Category comes from the service's trusted
// catalog data. It can be empty for an unresolved row from a previous snapshot.
type Line struct {
	ID       string
	SKU      string
	Category string
	Quantity int64
	Owned    bool
}

type Action struct {
	Kind     Kind
	LineID   string
	SKU      string
	Quantity int64
	Owned    bool
}

// Selection contains current facts for the targeted SKU and city.
type Selection struct {
	Category     string
	Selectable   bool
	CanMarkOwned bool
}

// Apply returns a separate slice on success and the unchanged input on error.
// lookup resolves a SKU on the same snapshot as the existing lines. newID
// provides a server-generated line ID for Add. The caller evaluates technical
// compatibility on the resulting lines and keeps manual conflicts as checks.
func Apply(lines []Line, action Action, lookup func(string) (Selection, bool), newID func() string) ([]Line, error) {
	ids := make(map[string]int, len(lines))
	categories := make(map[string]bool)
	for i, line := range lines {
		if strings.TrimSpace(line.ID) == "" || strings.TrimSpace(line.SKU) == "" {
			return lines, ErrInvalidLine
		}
		if _, exists := ids[line.ID]; exists {
			return lines, ErrInvalidLine
		}
		if line.Quantity < 1 {
			return lines, ErrInvalidQuantity
		}
		ids[line.ID] = i
		categories[line.Category] = true
	}

	if action.Kind == Add {
		if action.Quantity < 1 {
			return lines, ErrInvalidQuantity
		}
		selection, err := resolve(lookup, action.SKU, action.Owned)
		if err != nil {
			return lines, err
		}
		if err := checkStarter(selection.Category, categories); err != nil {
			return lines, err
		}
		if !repeatable(selection.Category) && (action.Quantity != 1 || categories[selection.Category]) {
			return lines, ErrRepeatNotAllowed
		}
		if newID == nil {
			return lines, ErrInvalidLine
		}
		id := newID()
		if _, exists := ids[id]; exists || strings.TrimSpace(id) == "" {
			return lines, ErrInvalidLine
		}
		return append(slices.Clone(lines), Line{
			ID: id, SKU: action.SKU, Category: selection.Category, Quantity: action.Quantity, Owned: action.Owned,
		}), nil
	}

	switch action.Kind {
	case Replace, Remove, SetQuantity:
	default:
		return lines, ErrInvalidAction
	}

	index, exists := ids[action.LineID]
	if !exists {
		return lines, ErrLineNotFound
	}
	if action.Kind == Remove {
		return slices.Delete(slices.Clone(lines), index, index+1), nil
	}

	line := lines[index]
	switch action.Kind {
	case Replace:
		selection, err := resolve(lookup, action.SKU, line.Owned)
		if err != nil {
			return lines, err
		}
		if selection.Category != line.Category {
			return lines, ErrInvalidCategory
		}
		if action.SKU != line.SKU {
			if err := checkStarter(line.Category, categories); err != nil {
				return lines, err
			}
		}
		line.SKU = action.SKU
	case SetQuantity:
		if action.Quantity < 1 {
			return lines, ErrInvalidQuantity
		}
		if !repeatable(line.Category) && action.Quantity != 1 {
			return lines, ErrRepeatNotAllowed
		}
		if action.Quantity > line.Quantity {
			if err := checkStarter(line.Category, categories); err != nil {
				return lines, err
			}
			selection, err := resolve(lookup, line.SKU, line.Owned)
			if err != nil {
				return lines, err
			}
			if selection.Category != line.Category {
				return lines, ErrInvalidCategory
			}
		}
		line.Quantity = action.Quantity
	}
	result := slices.Clone(lines)
	result[index] = line
	return result, nil
}

func resolve(lookup func(string) (Selection, bool), sku string, owned bool) (Selection, error) {
	if lookup == nil || strings.TrimSpace(sku) == "" {
		return Selection{}, ErrUnknownSKU
	}
	selection, found := lookup(sku)
	if !found {
		return Selection{}, ErrUnknownSKU
	}
	switch selection.Category {
	case "gpu", "memory", "cpu", "motherboard", "cooling", "storage", "case", "psu", "sound", "accessories", "peripherals":
	default:
		return Selection{}, ErrInvalidCategory
	}
	if owned && !selection.CanMarkOwned {
		return Selection{}, ErrCannotMarkOwned
	}
	if !owned && !selection.Selectable {
		return Selection{}, ErrNotAvailable
	}
	return selection, nil
}

func checkStarter(category string, categories map[string]bool) error {
	switch category {
	case "gpu", "memory", "cpu":
		return nil
	}
	if !categories["gpu"] || !categories["memory"] || !categories["cpu"] {
		return ErrStarterIncomplete
	}
	return nil
}

func repeatable(category string) bool {
	switch category {
	case "memory", "storage", "accessories", "peripherals":
		return true
	default:
		return false
	}
}
