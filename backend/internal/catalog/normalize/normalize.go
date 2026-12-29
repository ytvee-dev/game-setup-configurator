package normalize

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
)

type observation struct {
	RecordRef
	Category string
	Status   CheckStatus
	Fields   []occurrence
}

type occurrence struct {
	Section    string
	Order      int
	Name       string
	Value      json.RawMessage
	Unit       *string
	Source     string
	ObservedAt string
	Items      []string
}

// Normalize assembles a passport from the current White Wind observation and
// the selected official observation, if any. Raw records stay in the catalog store.
func Normalize(input Input) (Result, error) {
	retailer, err := readObservation(store.WhiteWind, input.WhiteWind)
	if err != nil {
		return Result{}, err
	}
	if strings.TrimSpace(retailer.SKU) == "" || strings.TrimSpace(retailer.URL) == "" || retailer.Category == "" || retailer.Category != input.Profile.Category {
		return Result{}, errors.New("White Wind observation must identify a SKU, card and profile category")
	}
	if err := validateProfile(input.Profile); err != nil {
		return Result{}, err
	}

	result := Result{
		Passport: Passport{
			NormalizerVersion: NormalizerVersion, SKU: retailer.SKU, Category: retailer.Category, Model: retailer.Model,
		},
		ManufacturerStatus: NotChecked,
	}
	var official observation
	if input.Manufacturer != nil {
		official, err = readObservation(store.Manufacturer, *input.Manufacturer)
		if err != nil {
			return Result{}, err
		}
		result.ManufacturerStatus = official.Status
		switch {
		case official.Status == Unavailable && sameAttempt(official.Model, retailer.Model):
			result.Reviews = append(result.Reviews, Review{Code: ReviewUnavailable, Record: official.RecordRef})
		case !sameModel(official.Model, retailer.Model):
			result.ManufacturerStatus = Mismatch
			result.Reviews = append(result.Reviews, Review{Code: ReviewMismatch, Record: official.RecordRef})
		}
	}
	result.Passport.Color = normalizeColor(retailer)
	if retailer.Model.Brand == "" || !slices.Contains(input.Profile.AllowedBrands, retailer.Model.Brand) {
		result.Exclusions = append(result.Exclusions, Exclusion{Code: UnknownBrand})
	}

	previous := result.matchPrevious(input.Previous)
	for _, rule := range input.Profile.Fields {
		var field Field
		switch result.ManufacturerStatus {
		case Found, FieldMissing:
			field = result.selectField(rule, official, retailer, slices.Contains(input.VerifiedMissing, rule.Key))
		case NotChecked, Unavailable:
			field = previousField(previous, rule)
		}
		if len(field.Value.Data) > 0 {
			result.Passport.Fields = append(result.Passport.Fields, field)
		} else if rule.Required {
			result.Exclusions = append(result.Exclusions, Exclusion{Code: MissingRequiredField, Key: rule.Key})
		}
	}
	return result, nil
}

func readObservation(source store.Source, record store.Record) (observation, error) {
	var payload struct {
		Category   string
		URL        string
		Status     CheckStatus
		ObservedAt string
		Fields     []occurrence
	}
	if err := json.Unmarshal(record.Payload, &payload); err != nil {
		return observation{}, fmt.Errorf("decode %s observation: %w", source, err)
	}
	observedAt := record.ObservedAt
	if observedAt == "" {
		observedAt = payload.ObservedAt
	}
	if _, err := time.Parse(time.RFC3339, observedAt); err != nil {
		return observation{}, fmt.Errorf("decode %s observation date: %w", source, err)
	}
	if source == store.Manufacturer {
		switch payload.Status {
		case Found, FieldMissing:
			if strings.TrimSpace(payload.URL) == "" {
				return observation{}, errors.New("checked manufacturer document must have a URL")
			}
		case Unavailable:
		default:
			return observation{}, fmt.Errorf("unrecognized manufacturer observation status %q", payload.Status)
		}
	}
	return observation{
		RecordRef: RecordRef{
			Source: source, Checksum: record.Checksum, SKU: record.SKU, Model: record.Model,
			URL: payload.URL, ObservedAt: observedAt,
		},
		Category: payload.Category, Status: payload.Status, Fields: payload.Fields,
	}, nil
}

func sameModel(first, second store.ModelIdentity) bool {
	return first == second &&
		strings.TrimSpace(first.ManufacturerCode) != "" &&
		strings.TrimSpace(first.Revision) != "" &&
		strings.TrimSpace(first.Brand) != "" &&
		strings.TrimSpace(first.Variant) != ""
}

// An unavailable check can report the assigned code and revision even when the
// source never returned an identity. This recognizes the attempt, not its values.
func sameAttempt(reported, retailer store.ModelIdentity) bool {
	return reported.ModelKey == retailer.ModelKey &&
		strings.TrimSpace(reported.ManufacturerCode) != "" &&
		strings.TrimSpace(reported.Revision) != "" &&
		(reported.Brand == "" || reported.Brand == retailer.Brand) &&
		(reported.Variant == "" || reported.Variant == retailer.Variant)
}

func validateProfile(profile Profile) error {
	fields := make(map[FieldKey]bool, len(profile.Fields))
	for _, rule := range profile.Fields {
		if strings.TrimSpace(rule.Key.Name) == "" || label(rule.Key.Name) == "color" || fields[rule.Key] {
			return fmt.Errorf("invalid or duplicate technical field %q under %q", rule.Key.Name, rule.Key.Condition)
		}
		fields[rule.Key] = true
	}
	return nil
}

func (result Result) matchPrevious(previous *Passport) *Passport {
	passport := result.Passport
	if previous != nil && previous.SKU == passport.SKU && previous.Category == passport.Category &&
		sameModel(previous.Model, passport.Model) {
		return previous
	}
	return nil
}

func previousField(previous *Passport, rule FieldRule) Field {
	if previous == nil {
		return Field{}
	}
	for _, field := range previous.Fields {
		if field.Key != rule.Key || rule.Unit != "" && comparableUnit(field.Value.Unit) != comparableUnit(rule.Unit) {
			continue
		}
		field.Reason = RetainedValue
		field.Value = cloneValue(field.Value)
		if field.MissingIn != nil {
			ref := *field.MissingIn
			field.MissingIn = &ref
		}
		return field
	}
	return Field{}
}

func cloneValue(value Value) Value {
	value.Data = bytes.Clone(value.Data)
	value.Evidence.Original = bytes.Clone(value.Evidence.Original)
	if value.Evidence.Unit != nil {
		unit := *value.Evidence.Unit
		value.Evidence.Unit = &unit
	}
	return value
}

func (result *Result) selectField(rule FieldRule, official, retailer observation, missing bool) Field {
	manufacturer, unresolved := result.readField(rule, official, rule.Manufacturer)
	whiteWind, _ := result.readField(rule, retailer, rule.WhiteWind)
	if len(manufacturer.Data) > 0 {
		if len(whiteWind.Data) > 0 && !equalValue(manufacturer, whiteWind) {
			result.Differences = append(result.Differences, Difference{
				Key: rule.Key, Manufacturer: manufacturer, WhiteWind: whiteWind,
			})
		}
		return Field{Key: rule.Key, Value: manufacturer, Reason: OfficialValue}
	}
	if missing && !unresolved && len(whiteWind.Data) > 0 {
		ref := official.RecordRef
		return Field{Key: rule.Key, Value: whiteWind, Reason: VerifiedFallback, MissingIn: &ref}
	}
	return Field{}
}

func (result *Result) readField(rule FieldRule, record observation, selector *Selector) (Value, bool) {
	if selector == nil {
		return Value{}, false
	}
	name, section := label(selector.Name), label(selector.Section)
	var selected Value
	var occurrences []Evidence
	var unresolved bool
	for _, field := range record.Fields {
		if label(field.Name) != name || label(field.Section) != section || absent(field.Value) {
			continue
		}
		evidence := field.evidence(record.RecordRef)
		occurrences = append(occurrences, evidence)
		candidate, ok := normalizeValue(evidence, rule.Unit)
		if !ok || len(selected.Data) > 0 && !equalValue(selected, candidate) {
			unresolved = true
			continue
		}
		if len(selected.Data) == 0 {
			selected = candidate
		}
	}
	if unresolved {
		result.Reviews = append(result.Reviews, Review{
			Code: ReviewField, Key: rule.Key, Record: record.RecordRef, Occurrences: occurrences,
		})
		return Value{}, true
	}
	return selected, false
}

func (field occurrence) evidence(record RecordRef) Evidence {
	return Evidence{
		Record: record, Section: field.Section, Order: field.Order, Name: field.Name, Original: field.Value,
		Unit: field.Unit, URL: field.Source, ObservedAt: field.ObservedAt,
	}
}

var labelHyphens = strings.NewReplacer("‐", "-", "‑", "-", "–", "-", "—", "-")

func label(value string) string {
	return strings.Join(strings.Fields(strings.ToLower(labelHyphens.Replace(value))), " ")
}
