package manufacturers

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/normalize"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
)

var (
	fixtureDate    = time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)
	htmlIdentity   = IdentityLabels{ManufacturerCode: ".code", Revision: ".revision", Brand: ".brand", Variant: ".variant", DocumentRevision: ".doc-rev"}
	fitIdentity    = store.ModelIdentity{ModelKey: store.ModelKey{ManufacturerCode: "FIT-001", Revision: "2.0"}, Brand: "Fixture", Variant: "Air"}
	memoryIdentity = store.ModelIdentity{ModelKey: store.ModelKey{ManufacturerCode: "KF560C36BWE2K2-32", Revision: "1.0"}, Brand: "Kingston", Variant: "White 2x16 GB kit"}
	heightStandard = normalize.FieldKey{Name: "height", Condition: "standard"}
	heightRadiator = normalize.FieldKey{Name: "height", Condition: "radiator"}
)

func TestCAT02CAT03OfficialDifferenceAndScopedFallback(t *testing.T) {
	original := fixture(t, "fit.html")
	revised := strings.Replace(original, "Not specified", "91", 1)
	server := htmlFixtureServer(t, map[string]string{"/original": original, "/revised": revised})
	network := fixtureNetwork(server)
	source := htmlSource(server.URL+"/original", ".mode")
	source.Missing = []MissingRule{{
		FieldKey: FieldKey{Name: heightRadiator.Name, Condition: heightRadiator.Condition},
		Section:  "Dimensions / radiator", Label: "Height", Marker: "Not specified",
	}}
	first := observeFixture(t, network, fitIdentity, []SourceSpec{source}, fixtureDate)
	if first.Status != fieldMissing || len(first.Fields) != 4 || len(first.Documents[0].Missing) != 1 ||
		first.Fields[1].Value != nil || textValue(first.Fields[1].OriginalValue) != "Not specified" ||
		first.Documents[0].Missing[0].Order != first.Fields[1].Order ||
		first.Fields[1].Source != source.URL || first.Fields[1].DocumentRevision != "Doc B" ||
		textValue(first.Fields[2].Value) != "0" || textValue(first.Fields[3].Value) != " keep original " {
		t.Fatalf("original field evidence lost: %#v %#v", first.Fields, first.Documents)
	}
	base := normalizeFixture(t, fitIdentity, "SKU-1", first, nil)
	requireValue(t, base, heightStandard, normalize.OfficialValue, "112")
	requireValue(t, base, heightRadiator, normalize.VerifiedFallback, "90")
	if !base.Admitted() || len(base.Differences) != 1 || string(base.Differences[0].WhiteWind.Data) != "110" ||
		string(base.Differences[0].Manufacturer.Data) != "112" {
		t.Fatalf("CAT-02 lost one side of the difference: %#v", base)
	}

	unknown := htmlSource(server.URL+"/original", ".mode")
	unknown.Coverage = []FieldKey{{Name: "offset", Condition: "standard"}}
	limited := observeFixture(t, network, fitIdentity, []SourceSpec{source, unknown}, fixtureDate)
	if verified := limited.verifiedMissing(); !slices.Equal(verified, []normalize.FieldKey{heightRadiator}) {
		t.Fatalf("unrelated scope should not suppress the proof: %v", verified)
	}
	unknown.Coverage = nil
	unproven := observeFixture(t, network, fitIdentity, []SourceSpec{source, unknown}, fixtureDate)
	if unproven.Status != found || len(unproven.verifiedMissing()) != 0 {
		t.Fatalf("an unknown scope must not support fallback: %#v", unproven)
	}
	doublyProven := observeFixture(t, network, fitIdentity, []SourceSpec{source, source}, fixtureDate)
	if verified := doublyProven.verifiedMissing(); !slices.Equal(verified, []normalize.FieldKey{heightRadiator}) {
		t.Fatalf("agreement across all sources should preserve proof: %v", verified)
	}

	newDoc := htmlSource(server.URL+"/revised", ".mode")
	update := observeFixture(t, network, fitIdentity, []SourceSpec{source, newDoc}, fixtureDate.Add(time.Hour))
	if len(update.verifiedMissing()) != 0 || update.Status != found {
		t.Fatalf("published value did not supersede missing evidence: %#v", update)
	}
	next := normalizeFixture(t, fitIdentity, "SKU-1", update, &base.Passport)
	updated := requireValue(t, next, heightRadiator, normalize.OfficialValue, "91")
	if updated.Value.Evidence.URL != newDoc.URL {
		t.Fatalf("published value has incorrect source: %#v", updated)
	}
	again := normalizeFixture(t, fitIdentity, "SKU-1", first, nil)
	if !reflect.DeepEqual(base, again) {
		t.Fatal("original passport could not be reproduced from the unchanged observation")
	}
}

func TestCAT04CAT05TimeoutAndWrongVariant(t *testing.T) {
	body := fixture(t, "fit.html")
	var timeouts atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/timeout":
			timeouts.Add(1)
			<-req.Context().Done()
		case "/other-revision":
			htmlReply(w, strings.Replace(body, ">2.0<", ">2.1<", 1))
		case "/other-variant":
			htmlReply(w, strings.Replace(body, ">Air<", ">Liquid<", 1))
		default:
			htmlReply(w, body)
		}
	}))
	t.Cleanup(server.Close)
	network := fixtureNetwork(server)
	network.source.Timeout = 150 * time.Millisecond
	official := htmlSource(server.URL+"/official", ".mode")
	timeout := htmlSource(server.URL+"/timeout", ".mode")
	first := observeFixture(t, network, fitIdentity, []SourceSpec{official}, fixtureDate)
	base := normalizeFixture(t, fitIdentity, "SKU-1", first, nil)
	requireValue(t, base, heightStandard, normalize.OfficialValue, "112")
	failed := observeFixture(t, network, fitIdentity, []SourceSpec{official, timeout}, fixtureDate.Add(time.Hour))
	if failed.Status != unavailable || len(failed.Fields) != 4 || failed.Documents[1].Issue != "source_timeout" ||
		timeouts.Load() != attempts || len(failed.verifiedMissing()) != 0 {
		t.Fatalf("timeout lost successful rows or looked like a missing parameter: %#v; attempts=%d", failed, timeouts.Load())
	}
	known := normalizeFixture(t, fitIdentity, "SKU-1", failed, &base.Passport)
	retained := requireValue(t, known, heightStandard, normalize.RetainedValue, "112")
	if retained.Value.Evidence.ObservedAt != fixtureDate.Format(time.RFC3339Nano) {
		t.Fatalf("timeout rewrote the prior confirmation date: %#v", retained)
	}
	fresh := normalizeFixture(t, fitIdentity, "SKU-2", failed, &base.Passport)
	if fresh.Admitted() || len(fresh.Passport.Fields) != 0 || fresh.ManufacturerStatus != normalize.Unavailable {
		t.Fatalf("timeout let a new SKU inherit an older passport or retail value: %#v", fresh)
	}

	for _, path := range []string{"/other-revision", "/other-variant"} {
		other := htmlSource(server.URL+path, ".mode")
		mismatch := observeFixture(t, network, fitIdentity, []SourceSpec{other}, fixtureDate)
		if mismatch.Status != unavailable || mismatch.Documents[0].Issue != "identity_mismatch" ||
			mismatch.Documents[0].Identity == nil || len(mismatch.Fields) > 0 || len(mismatch.verifiedMissing()) > 0 {
			t.Fatalf("CAT-05: a similar product supplied fields: %#v", mismatch)
		}
		result := normalizeFixture(t, fitIdentity, "SKU-2", mismatch, nil)
		if result.Admitted() || len(result.Passport.Fields) != 0 {
			t.Fatalf("another variant filled a required field: %#v", result)
		}
	}
}

func TestCAT09OfficialControlPairs(t *testing.T) {
	gpuID := store.ModelIdentity{ModelKey: store.ModelKey{ManufacturerCode: "NE75060U19P1-GB2063M", Revision: "1.0"}, Brand: "Palit", Variant: "White OC"}
	ssdID := store.ModelIdentity{ModelKey: store.ModelKey{ManufacturerCode: "SA400S37/480G", Revision: "1.0"}, Brand: "Kingston", Variant: "480 GB"}
	cpuID := store.ModelIdentity{ModelKey: store.ModelKey{ManufacturerCode: "100-000001015", Revision: "1.0"}, Brand: "AMD", Variant: "Tray"}
	docs := map[string]string{
		"/gpu": fixture(t, "gpu.html"),
		"/ssd": specificationHTML(ssdID, [][3]string{{"Interface", "SATA", ""}, {"Thickness", "7", "mm"},
			{"Sequential read", "500", "MB/s"}, {"Sequential write", "450", "MB/s"}}),
		"/cpu": specificationHTML(cpuID, [][3]string{{"Package", "Tray", ""}, {"Thermal solution", "Not included", ""}, {"Default TDP", "65", "W"}}),
	}
	pdfBody := fixture(t, "memory.pdf")
	damaged := fixture(t, "damaged.pdf")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/memory.pdf":
			w.Header().Set("Content-Type", "application/pdf")
			io.WriteString(w, pdfBody)
		case "/damaged.pdf":
			w.Header().Set("Content-Type", "application/pdf")
			io.WriteString(w, damaged)
		default:
			htmlReply(w, docs[req.URL.Path])
		}
	}))
	t.Cleanup(server.Close)
	network := fixtureNetwork(server)
	gpu := observeFixture(t, network, gpuID, []SourceSpec{htmlSource(server.URL+"/gpu", "")}, fixtureDate)
	assertRawFields(t, gpu, map[string]string{"Length": "262,1", "Height": "126,3", "Thickness": "40,1",
		"Graphics card power": " 145 ", "Recommended PSU": "550"})
	ssd := observeFixture(t, network, ssdID, []SourceSpec{htmlSource(server.URL+"/ssd", "")}, fixtureDate)
	assertRawFields(t, ssd, map[string]string{"Interface": "SATA", "Thickness": "7", "Sequential read": "500", "Sequential write": "450"})
	cpu := observeFixture(t, network, cpuID, []SourceSpec{htmlSource(server.URL+"/cpu", "")}, fixtureDate)
	assertRawFields(t, cpu, map[string]string{"Package": "Tray", "Thermal solution": "Not included", "Default TDP": "65"})
	memory := observeFixture(t, network, memoryIdentity, []SourceSpec{pdfSource(server.URL + "/memory.pdf")}, fixtureDate)
	if memory.Status != found || len(memory.Fields) != 4 || memory.Fields[2].Page != 1 || memory.Fields[3].Page != 2 ||
		memory.Fields[2].Name != memory.Fields[3].Name || memory.Fields[3].DocumentRevision != "A" ||
		memory.Fields[2].Section != "Kit specification / JEDEC" || memory.Fields[3].Section != "Performance profiles / XMP" ||
		memory.Fields[3].RawLine != "DDR5 data rate | 6000 | MT/s | XMP" ||
		textValue(memory.Fields[0].Value) != "2" || textValue(memory.Fields[1].Value) != "16" ||
		textValue(memory.Fields[2].Value) != "4800" || textValue(memory.Fields[3].Value) != "6000" {
		t.Fatalf("PDF lost pagination, original lines or RAM mode: %#v", memory)
	}
	for i, field := range memory.Fields {
		if field.Order != i+1 || field.Source != server.URL+"/memory.pdf" || field.ObservedAt != fixtureDate.Format(time.RFC3339Nano) {
			t.Fatalf("PDF provenance changed for row %d: %#v", i, field)
		}
	}
	failed := observeFixture(t, network, memoryIdentity, []SourceSpec{pdfSource(server.URL + "/damaged.pdf")}, fixtureDate)
	if failed.Status != unavailable || len(failed.Fields) != 0 || failed.Documents[0].Issue != "document_unrecognized" ||
		len(failed.verifiedMissing()) != 0 {
		t.Fatalf("damaged PDF accepted: %#v", failed)
	}
}

func TestSupportTableAndUnknownGrid(t *testing.T) {
	identity := store.ModelIdentity{ModelKey: store.ModelKey{ManufacturerCode: "BOARD-X", Revision: "1.0"}, Brand: "Fixture", Variant: "DDR5"}
	body := fixture(t, "support.html")
	wrong := strings.Replace(body, "Since BIOS", "Other heading", 1)
	server := htmlFixtureServer(t, map[string]string{"/support": body, "/changed": wrong})
	spec := &SupportTableSpec{
		Root: ".product", Identity: htmlIdentity, Table: ".support-list", Heading: ".support",
		Headers: []string{"CPU code", "Since BIOS", "Stepping"}, ConditionColumn: 0,
	}
	network := fixtureNetwork(server)
	source := SourceSpec{URL: server.URL + "/support", SupportTable: spec}
	result := observeFixture(t, network, identity, []SourceSpec{source}, fixtureDate)
	if result.Status != found || len(result.Fields) != 6 || result.Fields[1].Condition != "100-000001015" ||
		result.Fields[1].Section != "CPU support / 100-000001015" || textValue(result.Fields[1].Value) != " F10 " ||
		!slices.Equal(result.Fields[4].RawCells, []string{"100-000001017", "F11", "B2"}) {
		t.Fatalf("support table lost headers, rows, BIOS or applicability: %#v", result)
	}
	source.URL = server.URL + "/changed"
	changed := observeFixture(t, network, identity, []SourceSpec{source}, fixtureDate)
	if changed.Status != unavailable || changed.Documents[0].Issue != "document_unrecognized" ||
		len(changed.Fields) != 0 || len(changed.verifiedMissing()) != 0 {
		t.Fatalf("an unrecognized grid counted as proof: %#v", changed)
	}
}

func TestOfficialOriginsAndRedirects(t *testing.T) {
	var outside, accepted atomic.Int32
	foreign := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		outside.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(foreign.Close)
	body := fixture(t, "fit.html")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "" {
			t.Error("official source received service token")
		}
		switch req.URL.Path {
		case "/entry":
			http.Redirect(w, req, "/document", http.StatusFound)
		case "/document":
			accepted.Add(1)
			htmlReply(w, body)
		case "/foreign":
			http.Redirect(w, req, foreign.URL+"/document", http.StatusFound)
		}
	}))
	t.Cleanup(server.Close)
	network := fixtureNetwork(server)
	redirect := htmlSource(server.URL+"/entry", ".mode")
	redirect.Redirects = []string{server.URL + "/document"}
	model := modelSpec(fitIdentity, redirect)
	manifest := Manifest{Origins: map[string][]string{"Fixture": {server.URL}}, Models: []ModelSpec{model}}
	if _, err := manifest.validate(); err != nil {
		t.Fatal(err)
	}
	result := observeFixture(t, network, fitIdentity, []SourceSpec{redirect}, fixtureDate)
	if result.Status != found || result.URL != server.URL+"/document" || result.Fields[0].Source != result.URL ||
		result.Documents[0].RequestedURL != redirect.URL || accepted.Load() != 1 {
		t.Fatalf("approved redirect not followed with provenance: %#v", result)
	}
	redirect.Redirects = nil
	sameOrigin := observeFixture(t, network, fitIdentity, []SourceSpec{redirect}, fixtureDate)
	if sameOrigin.Documents[0].Issue != "redirect_denied" || accepted.Load() != 1 {
		t.Fatalf("unlisted same-origin redirect was followed: %#v", sameOrigin)
	}
	redirect.URL = server.URL + "/foreign"
	denied := observeFixture(t, network, fitIdentity, []SourceSpec{redirect}, fixtureDate)
	if denied.Documents[0].Issue != "redirect_denied" || outside.Load() != 0 {
		t.Fatalf("cross-origin redirect was followed: %#v", denied)
	}
	for _, bad := range []string{foreign.URL + "/document", "http" + strings.TrimPrefix(server.URL, "https") + "/document",
		server.URL + "/document#unapproved"} {
		redirect.URL = bad
		manifest.Models = []ModelSpec{modelSpec(fitIdentity, redirect)}
		if _, err := manifest.validate(); err == nil {
			t.Fatalf("manifest allowed unapproved URL %q", bad)
		}
	}
	redirect = htmlSource(server.URL+"/entry", ".mode")
	redirect.Redirects = []string{foreign.URL + "/document"}
	manifest.Models = []ModelSpec{modelSpec(fitIdentity, redirect)}
	if _, err := manifest.validate(); err == nil {
		t.Fatal("manifest accepted unapproved redirect origin")
	}
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func fixtureNetwork(server *httptest.Server) network {
	network := networkDefaults()
	network.source = server.Client()
	network.wait = func(context.Context, time.Duration) error { return nil }
	return network
}

func htmlFixtureServer(t *testing.T, docs map[string]string) *httptest.Server {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, ok := docs[req.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		htmlReply(w, body)
	}))
	t.Cleanup(server.Close)
	return server
}

func htmlReply(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.WriteString(w, body)
}

func specificationHTML(identity store.ModelIdentity, fields [][3]string) string {
	escape := html.EscapeString
	var body strings.Builder
	fmt.Fprintf(&body, `<article class="product"><p class="code">%s</p><p class="revision">%s</p><p class="brand">%s</p><p class="variant">%s</p>
		<p class="doc-rev">A</p><section class="specs"><h2>Technical specifications</h2><dl>`,
		escape(identity.ManufacturerCode), escape(identity.Revision), escape(identity.Brand), escape(identity.Variant))
	for _, field := range fields {
		fmt.Fprintf(&body, `<div class="row"><dt>%s</dt><dd class="value">%s</dd><dd class="unit">%s</dd></div>`,
			escape(field[0]), escape(field[1]), escape(field[2]))
	}
	body.WriteString("</dl></section></article>")
	return body.String()
}

func htmlSource(raw, condition string) SourceSpec {
	return SourceSpec{URL: raw, HTML: &HTMLSpec{
		Root: ".product", Identity: htmlIdentity,
		Sections: []HTMLSection{{Root: ".specs", Heading: "h2", Rows: ".row", Name: "dt", Value: ".value", Unit: ".unit", Condition: condition}},
	}}
}

func pdfSource(raw string) SourceSpec {
	columns := []string{"name", "value", "unit", "condition"}
	return SourceSpec{URL: raw, PDF: &PDFSpec{
		Identity: IdentityLabels{ManufacturerCode: "Part number: ", Revision: "Revision: ", Brand: "Brand: ",
			Variant: "Variant: ", DocumentRevision: "Document revision: "}, IdentityPage: 1,
		Sections: []PDFSection{
			{Page: 1, Heading: "Kit specification", End: "End kit specification", Separator: " | ", Columns: columns},
			{Page: 2, Heading: "Performance profiles", End: "End performance profiles", Separator: " | ", Columns: columns},
		},
	}}
}

func modelSpec(identity store.ModelIdentity, sources ...SourceSpec) ModelSpec {
	return ModelSpec{ModelKey: identity.ModelKey, Brand: identity.Brand, Variant: identity.Variant, Sources: sources}
}

func observeFixture(t *testing.T, network network, identity store.ModelIdentity, sources []SourceSpec, at time.Time) record {
	t.Helper()
	model := modelSpec(identity, sources...)
	entry, _, err := network.observe(t.Context(), model, func() time.Time { return at })
	if err != nil {
		t.Fatal(err)
	}
	return entry
}

func textValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func assertRawFields(t *testing.T, observed record, expected map[string]string) {
	t.Helper()
	raw := make(map[string]string)
	for _, field := range observed.Fields {
		raw[field.Name] = textValue(field.Value)
	}
	if observed.Status != found || !reflect.DeepEqual(raw, expected) {
		t.Fatalf("raw manufacturer fields = %#v; want %#v; status=%s", raw, expected, observed.Status)
	}
}

func normalizeFixture(t *testing.T, model store.ModelIdentity, sku string, observed record, previous *normalize.Passport) normalize.Result {
	t.Helper()
	wire, err := json.Marshal(observed)
	if err != nil {
		t.Fatal(err)
	}
	official := store.Record{Model: model, ObservedAt: observed.ObservedAt, Checksum: "fixture-official", Payload: wire}
	missing, err := VerifiedMissing(official)
	if err != nil {
		t.Fatal(err)
	}
	whiteWind := store.Record{
		SKU: sku, Model: model, ObservedAt: fixtureDate.Format(time.RFC3339Nano),
		Checksum: "fixture-retail", Payload: json.RawMessage(`{
			"category":"case","url":"https://retailer.example/sku","fields":[
				{"section":"Standard","order":1,"name":"Height","value":"110","unit":"mm","source":"https://retailer.example/sku","observedAt":"2026-12-17T08:00:00Z"},
				{"section":"Radiator","order":2,"name":"Height","value":"90","unit":"mm","source":"https://retailer.example/sku","observedAt":"2026-12-17T08:00:00Z"}
			]}`),
	}
	rules := []normalize.FieldRule{
		{Key: heightStandard, WhiteWind: &normalize.Selector{Section: "Standard", Name: "Height"},
			Manufacturer: &normalize.Selector{Section: "Dimensions / standard", Name: "Height"}, Unit: "mm", Required: true},
		{Key: heightRadiator, WhiteWind: &normalize.Selector{Section: "Radiator", Name: "Height"},
			Manufacturer: &normalize.Selector{Section: "Dimensions / radiator", Name: "Height"}, Unit: "mm"},
	}
	result, err := normalize.Normalize(normalize.Input{
		WhiteWind: whiteWind, Manufacturer: &official, VerifiedMissing: missing, Previous: previous,
		Profile: normalize.Profile{Category: "case", AllowedBrands: []string{"Fixture"}, Fields: rules},
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func requireValue(t *testing.T, result normalize.Result, key normalize.FieldKey, reason normalize.SelectionReason, value string) normalize.Field {
	t.Helper()
	for _, field := range result.Passport.Fields {
		if field.Key == key && field.Reason == reason && string(field.Value.Data) == value {
			return field
		}
	}
	t.Fatalf("field %v with value %s and reason %s missing: %#v", key, value, reason, result)
	return normalize.Field{}
}
