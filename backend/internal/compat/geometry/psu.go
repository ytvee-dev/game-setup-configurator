package geometry

import (
	"slices"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
)

type PSUOptions struct {
	Status  core.Status
	Fitting []string
	Unknown []string
}

// FitPSUFormats evaluates М01 before PSU selection. A confirmed format can
// preserve a conditional build while the choice is still pending.
func FitPSUFormats(formats []string, complete bool, length, gap, intrusion float64, limits map[string]float64) (PSUOptions, error) {
	result := PSUOptions{Status: core.Unknown}
	seen := make(map[string]bool, len(formats))
	for _, format := range formats {
		if seen[format] {
			continue
		}
		seen[format] = true
		status, _, err := Evaluate("М01", core.Applicable, true, nil, limits, length, format, intrusion, gap)
		if err != nil {
			return PSUOptions{Status: core.Unknown}, err
		}
		switch status {
		case core.Pass:
			result.Fitting = append(result.Fitting, format)
		case core.Unknown:
			result.Unknown = append(result.Unknown, format)
		}
	}
	slices.Sort(result.Fitting)
	slices.Sort(result.Unknown)
	switch {
	case complete && len(result.Fitting) == len(seen) && len(seen) > 0:
		result.Status = core.Pass
	case len(result.Fitting) > 0:
		result.Status = core.Pending
	case complete && len(result.Unknown) == 0:
		result.Status = core.Conflict
	}
	return result, nil
}
