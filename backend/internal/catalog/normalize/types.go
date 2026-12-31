// Package normalize builds a passport for one White Wind SKU from staged observations.
// It has no side effects and does not decide whether a snapshot may be published.
package normalize

import (
	"encoding/json"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
)

// FieldKey distinguishes parameters that describe different configurations of a product.
type FieldKey struct {
	Name      string
	Condition string
}

// Selector identifies a field occurrence in a source record. Use Section to
// distinguish conditions, such as dimensions of the product versus its packaging.
type Selector struct {
	Section string
	Name    string
}

// FieldRule maps source labels to one technical field in one condition.
// Unit selects a decimal measurement with this unit. Leave it empty to preserve
// the observed value and unit without interpreting them.
type FieldRule struct {
	Key          FieldKey
	WhiteWind    *Selector
	Manufacturer *Selector
	Unit         string
	Required     bool
}

// Profile supplies the category, exact allowed brand names and technical fields
// for admission. Use a synthetic profile until the catalog policy is approved.
type Profile struct {
	Category      string
	AllowedBrands []string
	Fields        []FieldRule
}

// Input contains paired observations in the staged store format. Manufacturer
// values require exact code, revision, brand and variant in the two Model values.
// An unavailable check needs only the assigned code and revision, with no
// contradiction in brand or variant.
type Input struct {
	WhiteWind    store.Record
	Manufacturer *store.Record
	// VerifiedMissing lists the specific fields and conditions whose absence
	// was established in Manufacturer's exact document. A missing row or the
	// record-level field_missing status alone does not establish this.
	VerifiedMissing []FieldKey
	// Previous is the last confirmed passport. It is eligible for reuse if the
	// exact SKU and identity still match and no fresh official passport is available.
	Previous *Passport
	Profile  Profile
}

type CheckStatus string

const (
	NotChecked   CheckStatus = "not_checked"
	Found        CheckStatus = "found"
	FieldMissing CheckStatus = "field_missing"
	Unavailable  CheckStatus = "unavailable"
	Mismatch     CheckStatus = "mismatch"
)

type RecordRef struct {
	Source     store.Source
	Checksum   string
	SKU        string
	Model      store.ModelIdentity
	URL        string
	ObservedAt string
}

// Evidence identifies the original occurrence, including its section and order,
// without replacing the original value or field-level source metadata.
type Evidence struct {
	Record     RecordRef
	Section    string
	Order      int
	Name       string
	Original   json.RawMessage
	Unit       *string
	URL        string
	ObservedAt string
}

type Value struct {
	Data     json.RawMessage
	Unit     string
	Evidence Evidence
}

// SelectionReason records why the value appears in the current passport.
type SelectionReason string

const (
	OfficialValue    SelectionReason = "official_value"
	VerifiedFallback SelectionReason = "verified_fallback"
	RetainedValue    SelectionReason = "retained_value"
)

type Field struct {
	Reason SelectionReason
	Key    FieldKey
	Value  Value
	// MissingIn points to the checked document when White Wind supplied a fallback.
	MissingIn *RecordRef
}

type Color struct {
	Values   []string
	Evidence Evidence
}

// NormalizerVersion identifies the rules that assembled the passport.
const NormalizerVersion = 2

type Passport struct {
	NormalizerVersion int
	SKU               string
	Category          string
	Model             store.ModelIdentity
	Fields            []Field
	Color             *Color
}

type Difference struct {
	Key          FieldKey
	Manufacturer Value
	WhiteWind    Value
}

type ReviewCode string

const (
	ReviewMismatch    ReviewCode = "manufacturer_mismatch"
	ReviewUnavailable ReviewCode = "manufacturer_unavailable"
	ReviewField       ReviewCode = "unresolved_field"
)

type Review struct {
	Code        ReviewCode
	Key         FieldKey
	Record      RecordRef
	Occurrences []Evidence
}

type ExclusionCode string

const (
	UnknownBrand         ExclusionCode = "unknown_brand"
	MissingRequiredField ExclusionCode = "missing_required_field"
)

type Exclusion struct {
	Code ExclusionCode
	Key  FieldKey
}

type Result struct {
	Passport           Passport
	ManufacturerStatus CheckStatus
	Differences        []Difference
	Reviews            []Review
	Exclusions         []Exclusion
}

// Admitted reports admission under the supplied profile only.
func (result Result) Admitted() bool {
	return result.Passport.NormalizerVersion > 0 && len(result.Exclusions) == 0
}
