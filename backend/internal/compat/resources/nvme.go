package resources

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
)

type PCIeMode struct {
	Generation int
	Lanes      int
}

type ModeList struct {
	Complete bool
	Modes    []PCIeMode
}

// MatchNVMe implements 35.3 for one active NVMe slot. The slot's modes must
// already reflect any lane sharing in the proposed layout.
func MatchNVMe(slot, drive ModeList) (core.Status, []PCIeMode, error) {
	for _, modes := range [2]ModeList{slot, drive} {
		for _, mode := range modes.Modes {
			if mode.Generation <= 0 || mode.Lanes <= 0 {
				return core.Unknown, nil, fmt.Errorf("invalid PCIe mode: generation %d, lanes %d", mode.Generation, mode.Lanes)
			}
		}
	}
	var common []PCIeMode
	for _, mode := range drive.Modes {
		if slices.Contains(slot.Modes, mode) {
			common = append(common, mode)
		}
	}
	if len(common) > 0 {
		slices.SortFunc(common, func(a, b PCIeMode) int {
			return cmp.Or(cmp.Compare(a.Generation, b.Generation), cmp.Compare(a.Lanes, b.Lanes))
		})
		return core.Pass, slices.Compact(common), nil
	}
	if slot.Complete && drive.Complete {
		return core.Conflict, nil, nil
	}
	return core.Unknown, nil, nil
}
