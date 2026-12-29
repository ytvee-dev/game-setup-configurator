package manufacturers

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/normalize"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
)

const (
	found        = "found"
	fieldMissing = "field_missing"
	unavailable  = "unavailable"
)

type record struct {
	store.ModelKey
	Brand      string     `json:"brand"`
	Variant    string     `json:"variant"`
	URL        string     `json:"url"`
	Status     string     `json:"status"`
	ObservedAt string     `json:"observedAt"`
	Fields     []field    `json:"fields"`
	Documents  []document `json:"documents"`
}

type document struct {
	RequestedURL   string            `json:"requestedUrl"`
	URL            string            `json:"url"`
	ObservedAt     string            `json:"observedAt"`
	Status         string            `json:"status"`
	Identity       *IdentityLabels   `json:"identity,omitempty"`
	IdentityPage   int               `json:"identityPage,omitempty"`
	Format         string            `json:"format"`
	Coverage       []FieldKey        `json:"coverage"`
	Missing        []missingEvidence `json:"missing,omitempty"`
	Issue          string            `json:"issue,omitempty"`
	RetryNotBefore *time.Time        `json:"retryNotBefore,omitempty"`
}

const (
	markerEvidence  = "marker"
	omittedEvidence = "omitted"
)

type missingEvidence struct {
	FieldKey
	Kind        string   `json:"kind"`
	Section     string   `json:"section"`
	Label       string   `json:"label"`
	Order       int      `json:"order"`
	Aliases     []string `json:"aliases,omitempty"`
	KnownLabels []string `json:"knownLabels,omitempty"`
}

type field struct {
	Section          string   `json:"section"`
	Order            int      `json:"order"`
	Name             string   `json:"name"`
	Value            *string  `json:"value"`
	OriginalValue    *string  `json:"originalValue,omitempty"`
	Unit             *string  `json:"unit"`
	Source           string   `json:"source"`
	ObservedAt       string   `json:"observedAt"`
	Document         int      `json:"document"`
	DocumentRevision string   `json:"documentRevision"`
	Condition        string   `json:"condition,omitempty"`
	Page             int      `json:"page,omitempty"`
	RawLine          string   `json:"rawLine,omitempty"`
	RawCells         []string `json:"rawCells,omitempty"`
	SectionComplete  bool     `json:"sectionComplete,omitempty"`
}

type issue struct {
	Code string `json:"code"`
	store.ModelKey
	URL            string     `json:"url,omitempty"`
	RetryNotBefore *time.Time `json:"retryNotBefore,omitempty"`
}

func (entry *record) add(doc document, fields []field, rules []MissingRule) {
	if doc.Status != unavailable {
		doc.Status = found
		docNumber := len(entry.Documents) + 1
		for i := range fields {
			fields[i].Order = len(entry.Fields) + i + 1
			fields[i].Document = docNumber
			fields[i].Source = doc.URL
			fields[i].ObservedAt = doc.ObservedAt
			fields[i].DocumentRevision = doc.Identity.DocumentRevision
		}
		doc.Missing = proveMissing(fields, docNumber, doc.Coverage, rules)
		for _, proof := range doc.Missing {
			if proof.Kind != markerEvidence {
				continue
			}
			field := &fields[proof.Order-len(entry.Fields)-1]
			if field.Value != nil {
				field.OriginalValue, field.Value = field.Value, nil
			}
		}
		if len(doc.Missing) > 0 {
			doc.Status = fieldMissing
		}
		entry.Fields = append(entry.Fields, fields...)
	}
	entry.Documents = append(entry.Documents, doc)
}

func proveMissing(fields []field, docNumber int, docCoverage []FieldKey, rules []MissingRule) []missingEvidence {
	var proofs []missingEvidence
	for _, rule := range rules {
		if rule.Omitted {
			if slices.Contains(docCoverage, rule.FieldKey) {
				if anchor := omissionAnchor(fields, docNumber, rule); anchor != nil {
					proofs = append(proofs, makeMissingEvidence(rule, omittedEvidence, anchor.Order))
				}
			}
			continue
		}
		var match *field
		for i := range fields {
			field := &fields[i]
			if strings.TrimSpace(field.Name) != rule.Label || strings.TrimSpace(field.Section) != rule.Section || field.Condition != rule.Condition {
				continue
			}
			if match != nil {
				match = nil
				break
			}
			match = field
		}
		if match != nil && match.Value != nil && strings.TrimSpace(*match.Value) == rule.Marker {
			proofs = append(proofs, makeMissingEvidence(rule, markerEvidence, match.Order))
		}
	}
	return proofs
}

func makeMissingEvidence(rule MissingRule, kind string, order int) missingEvidence {
	return missingEvidence{
		FieldKey: rule.FieldKey, Kind: kind, Section: rule.Section, Label: rule.Label, Order: order,
		Aliases: rule.Aliases, KnownLabels: rule.KnownLabels,
	}
}

func omissionAnchor(fields []field, docNumber int, rule MissingRule) *field {
	if !rule.validOmissionLabels() {
		return nil
	}
	var anchor *field
	for i := range fields {
		row := &fields[i]
		if row.Document != docNumber || parameterLabel(row.Section) != parameterLabel(rule.Section) {
			continue
		}
		name := parameterLabel(row.Name)
		if row.Condition != rule.Condition || !row.SectionComplete || name == parameterLabel(rule.Label) ||
			slices.ContainsFunc(rule.Aliases, func(alias string) bool { return parameterLabel(alias) == name }) ||
			!slices.ContainsFunc(rule.KnownLabels, func(known string) bool { return parameterLabel(known) == name }) {
			return nil
		}
		if anchor == nil {
			anchor = row
		}
	}
	return anchor
}

// Match the spelling normalization used by normalize for parameter selectors.
var parameterHyphens = strings.NewReplacer("‐", "-", "‑", "-", "–", "-", "—", "-")

func parameterLabel(value string) string {
	return strings.Join(strings.Fields(strings.ToLower(parameterHyphens.Replace(value))), " ")
}

func (entry record) verifiedMissing() []normalize.FieldKey {
	if len(entry.Documents) == 0 {
		return nil
	}
	var candidates []FieldKey
	for _, doc := range entry.Documents {
		if doc.Status != found && doc.Status != fieldMissing {
			return nil
		}
		for _, proof := range doc.Missing {
			if !slices.Contains(candidates, proof.FieldKey) {
				candidates = append(candidates, proof.FieldKey)
			}
		}
	}
	var keys []normalize.FieldKey
	for _, key := range candidates {
		if entry.provenInScope(key) {
			keys = append(keys, normalize.FieldKey{Name: key.Name, Condition: key.Condition})
		}
	}
	return keys
}

func (entry record) provenInScope(key FieldKey) bool {
	covered := false
	for i, doc := range entry.Documents {
		if !covers(doc.Coverage, key) {
			continue
		}
		covered = true
		if !slices.ContainsFunc(doc.Missing, func(proof missingEvidence) bool {
			if proof.FieldKey != key || proof.Order < 1 || proof.Order > len(entry.Fields) {
				return false
			}
			row := entry.Fields[proof.Order-1]
			if row.Document != i+1 || row.Order != proof.Order || row.Condition != key.Condition || row.Source != doc.URL {
				return false
			}
			switch proof.Kind {
			case markerEvidence, "":
				return row.Value == nil && row.OriginalValue != nil
			case omittedEvidence:
				if !slices.Contains(doc.Coverage, key) {
					return false
				}
				rule := MissingRule{
					FieldKey: key, Section: proof.Section, Label: proof.Label,
					Aliases: proof.Aliases, KnownLabels: proof.KnownLabels,
				}
				anchor := omissionAnchor(entry.Fields, i+1, rule)
				return anchor != nil && anchor.Order == proof.Order
			default:
				return false
			}
		}) {
			return false
		}
	}
	return covered
}

// VerifiedMissing returns the field and condition keys to pass through
// normalize.Input.VerifiedMissing for the corresponding staged observation.
func VerifiedMissing(observation store.Record) ([]normalize.FieldKey, error) {
	var entry record
	if err := json.Unmarshal(observation.Payload, &entry); err != nil {
		return nil, err
	}
	switch entry.Status {
	case unavailable:
		return nil, nil
	case found, fieldMissing:
		return entry.verifiedMissing(), nil
	default:
		return nil, errors.New("unrecognized manufacturer observation")
	}
}
