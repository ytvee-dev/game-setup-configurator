package enclosure

import "slices"

type Group string

const (
	System     Group = "system"
	Peripheral Group = "peripheral"
)

type Position struct {
	ID       string
	Name     string
	Group    Group
	Colors   []string // Normalized SKU colors from the catalog passport.
	Quantity uint
}

type ColorNotice struct {
	Group     Group
	Positions []Position
}

// ColorNotices returns at most one informational notice per group. Positions
// with an unknown color are included in the notice with an empty Colors list.
func ColorNotices(positions []Position) []ColorNotice {
	var notices []ColorNotice
	for _, group := range []Group{System, Peripheral} {
		var members []Position
		var shared []string
		known := 0
		for _, position := range positions {
			if position.Group != group {
				continue
			}
			position.Colors = slices.DeleteFunc(slices.Clone(position.Colors), func(color string) bool { return color == "" })
			members = append(members, position)
			if len(position.Colors) == 0 {
				continue
			}
			if known == 0 {
				shared = slices.Clone(position.Colors)
			} else {
				shared = slices.DeleteFunc(shared, func(color string) bool {
					return !slices.Contains(position.Colors, color)
				})
			}
			known++
		}
		if known >= 2 && len(shared) == 0 {
			notices = append(notices, ColorNotice{Group: group, Positions: members})
		}
	}
	return notices
}
