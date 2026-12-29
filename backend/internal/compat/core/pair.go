package core

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Direction identifies which member of the canonical pair is already selected.
type Direction uint8

const (
	DirectionA Direction = iota + 1
	DirectionB
)

type Side uint8

const (
	First Side = iota
	Second
)

type Field struct {
	Side Side
	Name string
}

type Part struct {
	ID     string
	Fields map[string]any
}

type Check struct {
	RuleID   string
	Reason   string
	Required bool
	Status   Status
	PartIDs  []string
}

// EvaluatePair binds fields to the native formula in canonical order. Under
// direction A the first part is selected; under B the second part is selected.
func EvaluatePair(rule Rule, fields []Field, direction Direction, selected, candidate Part, applies Applicability) (Check, error) {
	check := Check{RuleID: rule.ID, Reason: rule.Reason, Required: rule.Required, Status: Unknown}
	parts := [2]Part{selected, candidate}
	switch direction {
	case DirectionA:
	case DirectionB:
		parts[0], parts[1] = parts[1], parts[0]
	default:
		return check, fmt.Errorf("rule %q: invalid direction %d", rule.ID, direction)
	}
	for _, part := range parts {
		if part.ID != "" {
			check.PartIDs = append(check.PartIDs, part.ID)
		}
	}

	args := make([]any, len(fields))
	for i, field := range fields {
		if field.Side != First && field.Side != Second {
			return check, fmt.Errorf("rule %q: invalid side in argument %d", rule.ID, i+1)
		}
		args[i] = parts[field.Side].Fields[field.Name]
	}
	var err error
	check.Status, err = Evaluate(rule, applies, parts[0].ID != "" && parts[1].ID != "", args)
	return check, err
}

type Summary struct {
	Status     Status
	Required   []Check
	Advisories []Check
}

// Summarize reports one diagnostic for each reason and set of affected rows.
// Recommendations do not change the aggregate result of mandatory checks.
func Summarize(checks []Check) Summary {
	summary := Summary{Status: NotApplicable}
	findings := make([]Check, 0, len(checks))
	type cause struct {
		kind string
		rows string
	}
	index := make(map[cause]int)
	for _, check := range checks {
		if priority(check.Status) == 0 && check.Status != NotApplicable {
			check.Status = Unknown
		}
		if check.Required && priority(check.Status) > priority(summary.Status) {
			summary.Status = check.Status
		}
		if check.Status != Conflict && check.Status != Unknown {
			continue
		}

		check.PartIDs = slices.Clone(check.PartIDs)
		slices.Sort(check.PartIDs)
		check.PartIDs = slices.Compact(check.PartIDs)
		var rows strings.Builder
		for _, id := range check.PartIDs {
			rows.WriteString(strconv.Itoa(len(id)))
			rows.WriteByte(':')
			rows.WriteString(id)
		}
		kind := check.Reason
		if kind == "" {
			kind = check.RuleID
		}
		key := cause{kind: kind, rows: rows.String()}
		position, exists := index[key]
		if !exists {
			index[key] = len(findings)
			findings = append(findings, check)
			continue
		}
		previous := findings[position]
		if check.Required != previous.Required {
			if check.Required {
				findings[position] = check
			}
		} else if priority(check.Status) > priority(previous.Status) {
			findings[position] = check
		}
	}
	for _, check := range findings {
		if check.Required {
			summary.Required = append(summary.Required, check)
		} else {
			summary.Advisories = append(summary.Advisories, check)
		}
	}
	return summary
}

func priority(status Status) int {
	switch status {
	case Conflict:
		return 4
	case Unknown:
		return 3
	case Pending:
		return 2
	case Pass:
		return 1
	default:
		return 0
	}
}
