package manufacturers

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/normalize"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
)

func TestCAT03VerifiedOmissionInCompleteHTMLSection(t *testing.T) {
	const target = `<div class="row"><dt>Height</dt><dd class="value">Not specified</dd><dd class="unit">mm</dd><dd class="mode">radiator</dd></div>`
	const anchor = `<div class="row"><dt>Width</dt><dd class="value">93</dd><dd class="unit">mm</dd><dd class="mode">radiator</dd></div>`
	const confirmed = `<div class="row"><dt>  HEIGHT </dt><dd class="value">91</dd><dd class="unit">mm</dd><dd class="mode">radiator</dd></div>`
	const renamed = `<div class="row"><dt>Height (with radiator)</dt><dd class="value">91</dd><dd class="unit">mm</dd><dd class="mode">radiator</dd></div>`
	original := fixture(t, "fit.html")
	omitted := strings.Replace(original, target, anchor, 1)
	if omitted == original {
		t.Fatal("fixture no longer contains the parameter row to remove")
	}
	otherCondition := strings.Replace(anchor, ">radiator<", ">unrelated<", 1)
	server := htmlFixtureServer(t, map[string]string{
		"/omitted":         omitted,
		"/confirmed":       strings.Replace(original, target, confirmed+anchor, 1),
		"/renamed":         strings.Replace(original, target, renamed+anchor, 1),
		"/missing-section": strings.Replace(omitted, `class="specs"`, `class="removed"`, 1),
		"/unknown-row":     strings.Replace(omitted, anchor, anchor+`<div class="changed">Height 91 mm</div>`, 1),
		"/loose-text":      strings.Replace(omitted, anchor, anchor+"Height 91 mm", 1),
		"/other-condition": strings.Replace(omitted, anchor, otherCondition, 1),
	})
	network := fixtureNetwork(server)
	source := htmlSource(server.URL+"/omitted", ".mode")
	source.HTML.Sections[0].RowsContainer = "dl"
	key := FieldKey{Name: "height", Condition: "radiator"}
	source.Coverage = []FieldKey{key}
	source.Missing = []MissingRule{{FieldKey: key, Section: "Dimensions / radiator", Label: "Height", Omitted: true, KnownLabels: []string{"Width"}}}
	manifest := Manifest{Origins: map[string][]string{"Fixture": {server.URL}}, Models: []ModelSpec{modelSpec(fitIdentity, source)}}
	if _, err := manifest.validate(); err != nil {
		t.Fatal(err)
	}

	first := observeFixture(t, network, fitIdentity, []SourceSpec{source}, fixtureDate)
	doc := first.Documents[0]
	if first.Status != fieldMissing || len(doc.Missing) != 1 || len(first.Fields) != 4 {
		t.Fatalf("expected one omission without a synthetic field: %#v", first)
	}
	evidence := doc.Missing[0]
	witness := first.Fields[evidence.Order-1]
	if evidence.Kind != omittedEvidence || evidence.Section != "Dimensions / radiator" || evidence.FieldKey != key ||
		witness.Name != "Width" || textValue(witness.Value) != "93" || !witness.SectionComplete || witness.Source != doc.URL {
		t.Fatalf("omission lost its read anchor or modified the read value: %#v %#v", evidence, witness)
	}
	converted := normalizeFixture(t, fitIdentity, "SKU-1", first, nil)
	requireValue(t, converted, heightRadiator, normalize.VerifiedFallback, "90")

	for _, candidate := range []struct {
		path   string
		status string
	}{
		{"/confirmed", found},
		{"/other-condition", found},
		{"/missing-section", unavailable},
		{"/unknown-row", unavailable},
		{"/loose-text", unavailable},
	} {
		source.URL = server.URL + candidate.path
		observed := observeFixture(t, network, fitIdentity, []SourceSpec{source}, fixtureDate)
		if observed.Status != candidate.status || len(observed.verifiedMissing()) != 0 || len(observed.Documents[0].Missing) != 0 {
			t.Fatalf("%s yielded omission proof or wrong status: %#v", candidate.path, observed)
		}
		if candidate.path == "/confirmed" {
			requireValue(t, normalizeFixture(t, fitIdentity, "SKU-1", observed, nil), heightRadiator, normalize.OfficialValue, "91")
		}
	}

	source.URL = server.URL + "/renamed"
	for _, aliases := range [][]string{nil, {"Height (with radiator)"}} {
		source.Missing[0].Aliases = aliases
		observed := observeFixture(t, network, fitIdentity, []SourceSpec{source}, fixtureDate)
		if observed.Status != found || len(observed.Fields) != 5 || len(observed.Documents[0].Missing) != 0 ||
			observed.Fields[1].Name != "Height (with radiator)" || textValue(observed.Fields[1].Value) != "91" {
			t.Fatalf("renamed official label lost its raw value or allowed omission: aliases=%v observation=%#v", aliases, observed)
		}
		normalized := normalizeFixture(t, fitIdentity, "SKU-1", observed, nil)
		if slices.ContainsFunc(normalized.Passport.Fields, func(field normalize.Field) bool { return field.Key == heightRadiator }) {
			t.Fatalf("renamed official label enabled false White Wind fallback: %#v", normalized)
		}
		requireValue(t, normalized, heightStandard, normalize.OfficialValue, "112")
	}

	source.URL = server.URL + "/omitted"
	rule := source.Missing[0]
	for _, known := range [][]string{nil, {"Width", " height "}, {"Width", "HEIGHT (with radiator)"}} {
		invalid := source
		invalid.Missing = []MissingRule{rule}
		invalid.Missing[0].KnownLabels = known
		manifest.Models = []ModelSpec{modelSpec(fitIdentity, invalid)}
		if _, err := manifest.validate(); err == nil {
			t.Fatalf("manifest accepted missing or ambiguous neighbouring labels: %v", known)
		}
	}

	unscoped := source
	unscoped.Coverage = nil
	manifest.Models = []ModelSpec{modelSpec(fitIdentity, unscoped)}
	if _, err := manifest.validate(); err == nil {
		t.Fatal("omission mode must declare explicit field and condition coverage")
	}
	open := htmlSource(source.URL, ".mode")
	open.Coverage = source.Coverage
	open.Missing = source.Missing
	manifest.Models = []ModelSpec{modelSpec(fitIdentity, open)}
	if _, err := manifest.validate(); err == nil {
		t.Fatal("omission mode must supply a closed HTML layout")
	}
	source.Missing = nil
	noRule := observeFixture(t, network, fitIdentity, []SourceSpec{source}, fixtureDate)
	if noRule.Status != found || len(noRule.verifiedMissing()) != 0 {
		t.Fatalf("the missing row without an explicit rule became evidence: %#v", noRule)
	}
}

func TestCAT03VerifiedPDFOmissionKeepsPageAnchor(t *testing.T) {
	body := fixture(t, "memory.pdf")
	source := pdfSource("https://fixture.example/memory.pdf")
	key := FieldKey{Name: "memory_timing", Condition: "XMP"}
	source.Coverage = []FieldKey{key}
	source.Missing = []MissingRule{{FieldKey: key, Section: "Performance profiles / XMP", Label: "CAS latency", Omitted: true, KnownLabels: []string{"DDR5 data rate"}}}
	model := modelSpec(memoryIdentity, source)
	fields, identity, err := readPDF([]byte(body), model, *source.PDF)
	if err != nil {
		t.Fatal(err)
	}
	doc := document{URL: source.URL, Identity: identity, Coverage: source.Coverage, Status: found, ObservedAt: fixtureDate.Format(time.RFC3339Nano)}
	entry := record{Status: fieldMissing}
	entry.add(doc, fields, source.Missing)
	proofs := entry.Documents[0].Missing
	if len(proofs) != 1 || proofs[0].Kind != omittedEvidence || entry.Fields[proofs[0].Order-1].Page != 2 {
		t.Fatalf("PDF omission did not retain a page anchor: %#v", entry)
	}
	payload, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := VerifiedMissing(store.Record{Payload: payload})
	if err != nil || !slices.Equal(keys, []normalize.FieldKey{{Name: "memory_timing", Condition: "XMP"}}) {
		t.Fatalf("expected the proof for only the omitted XMP field: %v %v", keys, err)
	}
}
