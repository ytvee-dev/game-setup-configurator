package manufacturers

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
)

// Manifest is reviewed operator input. Origins groups the official origins by exact brand.
type Manifest struct {
	Origins map[string][]string `json:"origins"`
	Models  []ModelSpec         `json:"models"`
}

type ModelSpec struct {
	store.ModelKey
	Brand   string       `json:"brand"`
	Variant string       `json:"variant"`
	Sources []SourceSpec `json:"sources"`
}

type SourceSpec struct {
	URL          string            `json:"url"`
	Redirects    []string          `json:"redirects,omitempty"`
	HTML         *HTMLSpec         `json:"html,omitempty"`
	SupportTable *SupportTableSpec `json:"supportTable,omitempty"`
	PDF          *PDFSpec          `json:"pdf,omitempty"`
	// nil means that any technical field may be present. An explicit list
	// bounds coverage for missing-field decisions, without filtering raw rows.
	Coverage []FieldKey    `json:"coverage"`
	Missing  []MissingRule `json:"missing,omitempty"`
}

type FieldKey struct {
	Name      string `json:"name"`
	Condition string `json:"condition"`
}

type MissingRule struct {
	FieldKey
	Section     string   `json:"section"`
	Label       string   `json:"label"`
	Marker      string   `json:"marker,omitempty"`
	Omitted     bool     `json:"omitted,omitempty"`
	Aliases     []string `json:"aliases,omitempty"`
	KnownLabels []string `json:"knownLabels,omitempty"`
}

type IdentityLabels struct {
	ManufacturerCode string `json:"manufacturerCode"`
	Revision         string `json:"revision"`
	Brand            string `json:"brand"`
	Variant          string `json:"variant"`
	DocumentRevision string `json:"documentRevision"`
}

func (labels IdentityLabels) values() []string {
	return []string{labels.ManufacturerCode, labels.Revision, labels.Brand, labels.Variant, labels.DocumentRevision}
}

type HTMLSpec struct {
	Root     string         `json:"root"`
	Identity IdentityLabels `json:"identity"`
	Sections []HTMLSection  `json:"sections"`
}

type HTMLSection struct {
	Root          string `json:"root"`
	Heading       string `json:"heading"`
	Rows          string `json:"rows"`
	RowsContainer string `json:"rowsContainer,omitempty"`
	Name          string `json:"name"`
	Value         string `json:"value"`
	Unit          string `json:"unit,omitempty"`
	Condition     string `json:"condition,omitempty"`
}

type SupportTableSpec struct {
	Root            string         `json:"root"`
	Identity        IdentityLabels `json:"identity"`
	Table           string         `json:"table"`
	Heading         string         `json:"heading"`
	Headers         []string       `json:"headers"`
	ConditionColumn int            `json:"conditionColumn"`
}

type PDFSpec struct {
	// Identity contains literal prefixes, including their separators.
	Identity     IdentityLabels `json:"identity"`
	IdentityPage int            `json:"identityPage"`
	Sections     []PDFSection   `json:"sections"`
}

type PDFSection struct {
	Page      int    `json:"page"`
	Heading   string `json:"heading"`
	End       string `json:"end"`
	Separator string `json:"separator"`
	// Columns follow the document order. "name" and "value" are required.
	Columns []string `json:"columns"`
}

func (manifest Manifest) validate() (map[store.ModelKey]ModelSpec, error) {
	if len(manifest.Models) == 0 || len(manifest.Origins) == 0 {
		return nil, errors.New("manifest requires official origins and models")
	}
	origins := make(map[string][]string, len(manifest.Origins))
	for brand, urls := range manifest.Origins {
		if !exact(brand) || len(urls) == 0 {
			return nil, fmt.Errorf("invalid official origins for brand %q", brand)
		}
		for _, raw := range urls {
			target, err := httpURL(raw)
			if err != nil || target.Scheme != "https" || !originOnly(target) {
				return nil, fmt.Errorf("invalid HTTPS origin for brand %q", brand)
			}
			origins[brand] = append(origins[brand], origin(target))
		}
	}
	models := make(map[store.ModelKey]ModelSpec, len(manifest.Models))
	for _, model := range manifest.Models {
		if _, exists := models[model.ModelKey]; exists || !exact(model.ManufacturerCode) || !exact(model.Revision) ||
			!exact(model.Brand) || !exact(model.Variant) || len(model.Sources) == 0 {
			return nil, fmt.Errorf("invalid or duplicate model %q revision %q", model.ManufacturerCode, model.Revision)
		}
		seen := make(map[string]bool, len(model.Sources))
		for _, source := range model.Sources {
			if err := source.validate(origins[model.Brand]); err != nil {
				return nil, fmt.Errorf("model %q revision %q: %w", model.ManufacturerCode, model.Revision, err)
			}
			if seen[source.URL] {
				return nil, fmt.Errorf("duplicate document for model %q", model.ManufacturerCode)
			}
			seen[source.URL] = true
		}
		models[model.ModelKey] = model
	}
	return models, nil
}

func (source SourceSpec) validate(origins []string) error {
	for _, raw := range append([]string{source.URL}, source.Redirects...) {
		target, err := httpURL(raw)
		if err != nil || !slices.Contains(origins, origin(target)) {
			return errors.New("document or redirect is outside the model's official HTTPS origins")
		}
	}
	formats := 0
	if source.HTML != nil {
		formats++
		spec := source.HTML
		if !present(spec.Root) || !labelsValid(spec.Identity) || len(spec.Sections) == 0 {
			return errors.New("HTML requires a root, identity, and sections")
		}
		for _, section := range spec.Sections {
			if !allPresent(section.Root, section.Heading, section.Rows, section.Name, section.Value) {
				return errors.New("invalid HTML section")
			}
		}
	}
	if source.SupportTable != nil {
		formats++
		spec := source.SupportTable
		if !allPresent(spec.Root, spec.Table, spec.Heading) || !labelsValid(spec.Identity) ||
			len(spec.Headers) < 2 || spec.ConditionColumn < 0 || spec.ConditionColumn >= len(spec.Headers) ||
			!allPresent(spec.Headers...) {
			return errors.New("invalid support table layout")
		}
	}
	if source.PDF != nil {
		formats++
		spec := source.PDF
		if !labelsValid(spec.Identity) || spec.IdentityPage < 1 || len(spec.Sections) == 0 {
			return errors.New("PDF requires an identity page and labelled sections")
		}
		for _, section := range spec.Sections {
			if section.Page < 1 || !allPresent(section.Heading, section.End) || section.Heading == section.End ||
				section.Separator == "" || !validPDFColumns(section.Columns) {
				return errors.New("invalid PDF section")
			}
		}
	}
	if formats != 1 {
		return errors.New("document requires exactly one parser layout")
	}
	for _, key := range source.Coverage {
		if !exact(key.Name) || strings.TrimSpace(key.Condition) != key.Condition {
			return errors.New("invalid field coverage")
		}
	}
	for _, rule := range source.Missing {
		if !exact(rule.Name) || strings.TrimSpace(rule.Condition) != rule.Condition || !allPresent(rule.Section, rule.Label) ||
			!covers(source.Coverage, rule.FieldKey) {
			return errors.New("invalid missing-field rule or rule outside the declared coverage")
		}
		if rule.Omitted {
			if rule.Marker != "" || !slices.Contains(source.Coverage, rule.FieldKey) {
				return errors.New("omission requires explicit field coverage and no marker")
			}
			if !rule.validOmissionLabels() {
				return errors.New("omission requires known neighbouring labels distinct from the target and its aliases")
			}
			if source.HTML != nil && !slices.ContainsFunc(source.HTML.Sections, func(section HTMLSection) bool {
				return present(section.RowsContainer)
			}) {
				return errors.New("HTML omission requires a closed rowsContainer")
			}
		} else if !present(rule.Marker) || len(rule.Aliases) > 0 || len(rule.KnownLabels) > 0 {
			return errors.New("marker mode requires a marker; aliases and known labels are for omissions")
		}
	}
	return nil
}

func (rule MissingRule) validOmissionLabels() bool {
	if len(rule.KnownLabels) == 0 {
		return false
	}
	seen := map[string]bool{}
	for _, ordered := range [][]string{{rule.Label}, rule.Aliases, rule.KnownLabels} {
		for _, label := range ordered {
			normalized := parameterLabel(label)
			if normalized == "" || seen[normalized] {
				return false
			}
			seen[normalized] = true
		}
	}
	return true
}

func validPDFColumns(columns []string) bool {
	seen := map[string]bool{}
	for _, col := range columns {
		if seen[col] || (col != "name" && col != "value" && col != "unit" && col != "condition") {
			return false
		}
		seen[col] = true
	}
	return seen["name"] && seen["value"]
}

func labelsValid(labels IdentityLabels) bool {
	return allPresent(labels.values()...)
}

func covers(coverage []FieldKey, key FieldKey) bool {
	return coverage == nil || slices.Contains(coverage, key)
}

func present(value string) bool {
	return strings.TrimSpace(value) != ""
}

func allPresent(values ...string) bool {
	for _, value := range values {
		if !present(value) {
			return false
		}
	}
	return true
}

func exact(value string) bool {
	return value != "" && strings.TrimSpace(value) == value
}

func httpURL(raw string) (*url.URL, error) {
	target, err := url.Parse(raw)
	if err != nil || !exact(raw) || strings.Contains(raw, "#") || target.Hostname() == "" || target.User != nil ||
		target.Opaque != "" || (target.Scheme != "http" && target.Scheme != "https") {
		return nil, errors.New("invalid HTTP URL")
	}
	return target, nil
}

func origin(target *url.URL) string {
	return target.Scheme + "://" + strings.ToLower(target.Host)
}

func originOnly(target *url.URL) bool {
	return (target.Path == "" || target.Path == "/") && target.RawQuery == "" && !target.ForceQuery
}

func loopback(target *url.URL) bool {
	ip, err := netip.ParseAddr(target.Hostname())
	return err == nil && ip.IsLoopback()
}
