package resources

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
)

// Group describes the known assignments for one device or set of connections.
// A complete group with no options has no possible assignment.
type Group struct {
	ID       string
	Complete bool
	Optional bool
	Options  []Option
}

// Option claims exclusive resources and may disable other resources in the
// same layout. Resource IDs refer to the same ports across all options.
type Option struct {
	ID       string
	Takes    []string
	Disables []string
}

type Layout struct {
	Assignments map[string]string
	Occupied    []string
	Disabled    []string
}

type Result struct {
	Status core.Status
	Layout *Layout
	// UnassignedOptional gives one advisory outcome per omitted optional group.
	UnassignedOptional map[string]core.Status
}

type selectedOption struct {
	group  string
	option Option
}

// Search finds a confirmed layout, preserving as many optional groups as
// possible once all required groups are served. Fixed checks are independent
// of assignments. Check can validate mode changes and other constraints that
// depend on the complete layout and must treat it as read-only.
// Candidate order is stable across input order.
func Search(groups []Group, fixed []core.Check, check func(Layout) ([]core.Check, error)) (Result, error) {
	ordered, err := orderGroups(groups)
	if err != nil {
		return Result{Status: core.Unknown}, err
	}
	if core.Summarize(fixed).Status == core.Conflict {
		return Result{Status: core.Conflict}, nil
	}

	var complete, optional []Group
	required := 0
	for _, group := range ordered {
		switch {
		case group.Optional:
			optional = append(optional, group)
		default:
			required++
			if group.Complete {
				complete = append(complete, group)
			}
		}
	}

	incomplete := len(complete) < required
	if incomplete && !hasLayout(complete) {
		return Result{Status: core.Conflict}, nil
	}

	var result Result
	bestOptional := -1
	failedStatus := core.Conflict
	uncertainOptional := make(map[string]bool)
	visitLayouts(ordered, nil, func(selected []selectedOption) bool {
		layout := makeLayout(selected)
		checks := fixed
		if check != nil {
			var dependent []core.Check
			dependent, err = check(layout)
			if err != nil {
				return true
			}
			checks = slices.Concat(fixed, dependent)
		}
		status := core.Summarize(checks).Status
		switch status {
		case core.Conflict:
			return false
		case core.Unknown, core.Pending:
			if failedStatus != core.Unknown {
				failedStatus = status
			}
			for _, item := range selected[required:] {
				uncertainOptional[item.group] = true
			}
			return false
		case core.NotApplicable:
			if required > 0 {
				status = core.Pass
			}
		}

		servedOptional := len(selected) - required
		if servedOptional <= bestOptional {
			return false
		}
		bestOptional = servedOptional
		result = Result{Status: status, Layout: &layout}
		return servedOptional == len(optional)
	})
	if err != nil {
		return Result{Status: core.Unknown}, err
	}
	if result.Layout == nil {
		if incomplete {
			failedStatus = core.Unknown
		}
		return Result{Status: failedStatus}, nil
	}

	result.UnassignedOptional = make(map[string]core.Status)
	for _, group := range optional {
		if _, assigned := result.Layout.Assignments[group.ID]; assigned {
			continue
		}
		uncertain := !group.Complete || uncertainOptional[group.ID]
		if !uncertain && incomplete {
			group.Optional = false
			uncertain = hasLayout(append(complete, group))
		}
		if uncertain {
			result.UnassignedOptional[group.ID] = core.Unknown
		} else {
			result.UnassignedOptional[group.ID] = core.Conflict
		}
	}
	return result, nil
}

func orderGroups(groups []Group) ([]Group, error) {
	ordered := slices.Clone(groups)
	slices.SortFunc(ordered, func(a, b Group) int {
		if a.Optional != b.Optional {
			if a.Optional {
				return 1
			}
			return -1
		}
		return strings.Compare(a.ID, b.ID)
	})
	groupIDs := make(map[string]bool, len(ordered))
	for i := range ordered {
		group := &ordered[i]
		if strings.TrimSpace(group.ID) == "" || groupIDs[group.ID] {
			return nil, fmt.Errorf("invalid or duplicate resource group %q", group.ID)
		}
		groupIDs[group.ID] = true
		group.Options = slices.Clone(group.Options)
		slices.SortFunc(group.Options, func(a, b Option) int { return strings.Compare(a.ID, b.ID) })
		for j, option := range group.Options {
			if strings.TrimSpace(option.ID) == "" || (j > 0 && option.ID == group.Options[j-1].ID) {
				return nil, fmt.Errorf("resource group %q: invalid or duplicate option %q", group.ID, option.ID)
			}
			for _, resource := range slices.Concat(option.Takes, option.Disables) {
				if strings.TrimSpace(resource) == "" {
					return nil, fmt.Errorf("resource group %q, option %q: empty resource ID", group.ID, option.ID)
				}
			}
		}
	}
	return ordered, nil
}

// hasLayout proves structural feasibility without interpreting dependent checks.
func hasLayout(groups []Group) bool {
	return visitLayouts(groups, nil, func([]selectedOption) bool { return true })
}

func visitLayouts(groups []Group, selected []selectedOption, visit func([]selectedOption) bool) bool {
	if len(groups) == 0 {
		return visit(selected)
	}
	group := groups[0]
	for _, option := range group.Options {
		if canPlace(option, selected) && visitLayouts(groups[1:], append(selected, selectedOption{group.ID, option}), visit) {
			return true
		}
	}
	return group.Optional && visitLayouts(groups[1:], selected, visit)
}

func canPlace(option Option, selected []selectedOption) bool {
	for i, resource := range option.Takes {
		if slices.Contains(option.Takes[:i], resource) || slices.Contains(option.Disables, resource) {
			return false
		}
		for _, other := range selected {
			if slices.Contains(other.option.Takes, resource) || slices.Contains(other.option.Disables, resource) {
				return false
			}
		}
	}
	for _, resource := range option.Disables {
		for _, other := range selected {
			if slices.Contains(other.option.Takes, resource) {
				return false
			}
		}
	}
	return true
}

func makeLayout(selected []selectedOption) Layout {
	layout := Layout{Assignments: make(map[string]string, len(selected))}
	for _, item := range selected {
		layout.Assignments[item.group] = item.option.ID
		layout.Occupied = append(layout.Occupied, item.option.Takes...)
		layout.Disabled = append(layout.Disabled, item.option.Disables...)
	}
	slices.Sort(layout.Occupied)
	slices.Sort(layout.Disabled)
	layout.Disabled = slices.Compact(layout.Disabled)
	return layout
}
