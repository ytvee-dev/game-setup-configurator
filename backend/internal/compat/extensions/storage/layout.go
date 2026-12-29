package storage

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/resources"
)

// Variant contains ports for one documented CPU and lane configuration.
// Disabled resources include side effects such as unavailable USB4 ports.
type Variant struct {
	ID            string
	Ports         []Port
	OccupiedPorts []string
	Disabled      []string
}

type Input struct {
	Drives       []Drive
	PrimaryDrive string
	Variants     []Variant
	// Complete indicates that all active configurations and ports are represented.
	Complete          bool
	RequiredResources []string
}

type Layout struct {
	VariantID   string
	Assignments []Assignment
	Disabled    []string
}

type Potential struct {
	VariantID string
	PortID    string
	Mode      resources.PCIeMode
	Headroom  bool
}

type Rejection struct {
	VariantID  string
	DriveID    string
	PortID     string
	ResourceID string
	Cause      string
	Rule       string
	Status     core.Status
}

type Result struct {
	Status           core.Status
	Layout           *Layout
	Alternative      *Layout
	PrimaryPotential *Potential
	Rejections       []Rejection
}

type scoredLayout struct {
	layout      Layout
	primaryRate int
	otherRate   int
}

func (candidate scoredLayout) better(current *scoredLayout) bool {
	return current == nil || cmp.Or(
		cmp.Compare(candidate.primaryRate, current.primaryRate),
		cmp.Compare(len(current.layout.Disabled), len(candidate.layout.Disabled)),
		cmp.Compare(candidate.otherRate, current.otherRate),
	) > 0
}

// Choose evaluates all drives together within each documented configuration.
// Unknown candidate pairs may prevent a conflict verdict but cannot occupy a port
// in the confirmed result.
func Choose(input Input) (Result, error) {
	out := Result{Status: core.NotApplicable}
	if len(input.Drives) == 0 {
		return out, nil
	}
	drives := sortedByID(input.Drives, func(d Drive) string { return d.ID })
	variants := sortedByID(input.Variants, func(v Variant) string { return v.ID })
	if err := validateIDs(drives, func(d Drive) string { return d.ID }, "drive"); err != nil {
		return Result{Status: core.Unknown}, err
	}
	if err := validateIDs(variants, func(v Variant) string { return v.ID }, "variant"); err != nil {
		return Result{Status: core.Unknown}, err
	}
	primary := slices.IndexFunc(drives, func(d Drive) bool { return d.ID == input.PrimaryDrive })
	if primary == -1 && input.PrimaryDrive != "" {
		return Result{Status: core.Unknown}, fmt.Errorf("unknown primary drive %q", input.PrimaryDrive)
	}

	var best, unrestricted *scoredLayout
	uncertain := !input.Complete
	for _, variant := range variants {
		ports := sortedByID(variant.Ports, func(p Port) string { return p.ID })
		if err := validateIDs(ports, func(p Port) string { return p.ID }, "port"); err != nil {
			return Result{Status: core.Unknown}, err
		}
		disabled := slices.Clone(variant.Disabled)
		slices.Sort(disabled)
		disabled = slices.Compact(disabled)
		if i := slices.IndexFunc(disabled, func(id string) bool { return slices.Contains(input.RequiredResources, id) }); i >= 0 {
			out.Rejections = append(out.Rejections, Rejection{
				VariantID: variant.ID, ResourceID: disabled[i], Cause: "required_resource_disabled", Rule: "35.4", Status: core.Conflict,
			})
			continue
		}

		available := ports[:0]
		for _, port := range ports {
			cause := ""
			switch {
			case slices.Contains(variant.OccupiedPorts, port.ID):
				cause = "port_occupied"
			case slices.Contains(disabled, port.ID):
				cause = "port_disabled"
			default:
				available = append(available, port)
			}
			if cause != "" {
				out.Rejections = append(out.Rejections, Rejection{
					VariantID: variant.ID, PortID: port.ID, Cause: cause, Rule: "35.4", Status: core.Conflict,
				})
			}
		}

		groups := make([][]portMatch, len(drives))
		for i, drive := range drives {
			for _, port := range available {
				match, err := matchPort(drive, port)
				if err != nil {
					return Result{Status: core.Unknown}, fmt.Errorf("drive %q, variant %q, port %q: %w", drive.ID, variant.ID, port.ID, err)
				}
				if match.status != core.Pass {
					out.Rejections = append(out.Rejections, Rejection{VariantID: variant.ID, DriveID: drive.ID, PortID: port.ID, Rule: match.rule, Status: match.status})
				}
				if match.status != core.Conflict {
					groups[i] = append(groups[i], match)
				}
			}
		}

		fixedPossible, unrestrictedPossible := false, false
		visitAssignments(groups, nil, func(matches []portMatch) {
			fixed := true
			confirmed := true
			for i, match := range matches {
				fixed = fixed && (drives[i].FixedPort == "" || drives[i].FixedPort == match.assignment.PortID)
				confirmed = confirmed && match.status == core.Pass
			}
			fixedPossible = fixedPossible || fixed
			unrestrictedPossible = true
			if !confirmed {
				uncertain = uncertain || fixed
				return
			}
			candidate := scoredLayout{layout: Layout{VariantID: variant.ID, Disabled: disabled}}
			for i, match := range matches {
				candidate.layout.Assignments = append(candidate.layout.Assignments, match.assignment)
				speed := rate(match.assignment.Mode)
				if i == primary {
					candidate.primaryRate = speed
					if fixed && speed > 0 && (out.PrimaryPotential == nil || rate(match.peak) > rate(out.PrimaryPotential.Mode)) {
						out.PrimaryPotential = &Potential{VariantID: variant.ID, PortID: match.assignment.PortID, Mode: match.peak}
					}
				} else {
					candidate.otherRate += speed
				}
			}
			if fixed && candidate.better(best) {
				best = &candidate
			}
			if candidate.better(unrestricted) {
				unrestricted = &candidate
			}
		})
		if !fixedPossible {
			cause := "no_joint_assignment"
			if unrestrictedPossible {
				cause = "manual_port_unavailable"
			}
			out.Rejections = append(out.Rejections, Rejection{VariantID: variant.ID, Cause: cause, Rule: "35.4", Status: core.Conflict})
		}
	}
	out.Status = core.Conflict
	if input.Complete && len(variants) == 0 {
		out.Rejections = append(out.Rejections, Rejection{Cause: "no_active_configuration", Rule: "35.4", Status: core.Conflict})
	}
	if best != nil {
		out.Status = core.Pass
		out.Layout = &best.layout
		if out.PrimaryPotential != nil {
			out.PrimaryPotential.Headroom = rate(out.PrimaryPotential.Mode) > best.primaryRate
		}
	} else if uncertain {
		out.Status = core.Unknown
	}
	if unrestricted != nil && unrestricted.better(best) {
		out.Alternative = &unrestricted.layout
	}
	return out, nil
}

func visitAssignments(groups [][]portMatch, assigned []portMatch, visit func([]portMatch)) {
	if len(groups) == 0 {
		visit(assigned)
		return
	}
	for _, match := range groups[0] {
		if !slices.ContainsFunc(assigned, func(other portMatch) bool {
			return match.assignment.PortID == other.assignment.PortID
		}) {
			visitAssignments(groups[1:], append(assigned, match), visit)
		}
	}
}

func sortedByID[T any](items []T, id func(T) string) []T {
	ordered := slices.Clone(items)
	slices.SortFunc(ordered, func(a, b T) int { return strings.Compare(id(a), id(b)) })
	return ordered
}

func validateIDs[T any](items []T, id func(T) string, name string) error {
	for i, item := range items {
		if strings.TrimSpace(id(item)) == "" || (i > 0 && id(item) == id(items[i-1])) {
			return fmt.Errorf("invalid or duplicate %s ID %q", name, id(item))
		}
	}
	return nil
}
