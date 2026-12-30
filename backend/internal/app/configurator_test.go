package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/build/service"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/query"
	configapi "github.com/ytvee-dev/gaming-setup-configurator-backend/internal/httpapi/configurator"
)

func TestManualBuildOnPublishedSnapshot(t *testing.T) {
	server := New(t.TempDir(), "")
	if err := server.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.ResetBootstrapState() })
	if err := server.RunAllMigrations(); err != nil {
		t.Fatal(err)
	}
	router, err := apis.NewRouter(server)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.OnServe().Trigger(&core.ServeEvent{App: server, Router: router}); err != nil {
		t.Fatal(err)
	}
	fixture := configapi.Handler{Check: func(_ service.Needs, lines []service.ResolvedLine) ([]service.Check, []service.Recommendation) {
		for _, line := range lines {
			if line.SKU == "G0" {
				return []service.Check{{RuleID: "fixture.gpu", LineIDs: []string{line.ID}, State: false}}, nil
			}
		}
		return nil, nil
	}}
	router.Group("/fixture").POST("/configurator", fixture.Configure)
	handler, err := router.BuildMux()
	if err != nil {
		t.Fatal(err)
	}

	const configurator = "/api/pilot/configurator"
	const preview = "/api/pilot/preview"
	context := map[string]any{
		"requestId": "request-1", "sessionId": "session-1", "revision": 3,
		"catalogVersion": nil, "cityId": "ala",
		"needs": service.Needs{BudgetKzt: new(int64(400000)), Games: []string{},
			USB: []service.USBNeed{}, Peripherals: []string{}},
		"lines": []service.Line{},
	}
	type result struct {
		RequestID      string
		SessionID      string
		Revision       int64
		CatalogVersion string
		Code           string
		Build          service.Build
		Page           struct {
			Items      []query.Product
			NextCursor *string
		}
	}
	post := func(path string, body any, status int) result {
		t.Helper()
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(payload))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != status {
			t.Fatalf("%s status = %d, want %d: %s", path, response.Code, status, response.Body)
		}
		var decoded result
		if err := json.Unmarshal(response.Body.Bytes(), &decoded); err != nil {
			t.Fatal(err)
		}
		if decoded.RequestID != "request-1" {
			t.Fatalf("unexpected request ID: %q", decoded.RequestID)
		}
		return decoded
	}
	edit := func(operation map[string]any, status int) result {
		t.Helper()
		return post(configurator, map[string]any{"context": context, "action": operation}, status)
	}
	useLines := func(build service.Build) {
		lines := make([]service.Line, 0, len(build.Lines))
		for _, line := range build.Lines {
			lines = append(lines, line.Line)
		}
		context["lines"] = lines
	}
	add := func(sku string, owned bool) service.Build {
		t.Helper()
		build := edit(map[string]any{"type": "add", "sku": sku, "quantity": 1, "owned": owned}, 200).Build
		useLines(build)
		return build
	}
	if got := post(preview, context, 503).Code; got != "catalog_unavailable" {
		t.Fatalf("before publishing: %q", got)
	}
	observedAt := time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)
	product := func(sku, category string, price int64, available bool) query.Projection {
		p := query.Projection{SKU: sku, Category: category, Title: sku, URL: "https://store.example/" + sku,
			ObservedAt: observedAt, PriceKzt: &price, StockComplete: true, Facets: map[string][]string{"brand": {"Test"}}}
		if available {
			p.CityOffers = []query.CityOffer{{CityID: "ala", PriceKzt: &price}}
		}
		return p
	}
	products := []query.Projection{
		product("G0", "gpu", 200000, true), product("G1", "gpu", 300000, true), product("G2", "gpu", 350000, true), product("G3", "gpu", 100000, false),
		product("R1", "memory", 30000, true), product("C1", "cpu", 75000, true), product("B1", "motherboard", 50000, true),
	}
	if err := query.StageVersion(server, "snap-11", products); err != nil {
		t.Fatal(err)
	}
	if err := query.StageVersion(server, "draft-12", []query.Projection{product("G1", "gpu", 1, true)}); err != nil {
		t.Fatal(err)
	}
	collection, err := server.FindCollectionByNameOrId(index.CollectionName)
	if err != nil {
		t.Fatal(err)
	}
	pointer := core.NewRecord(collection)
	pointer.Id = index.PublishedID
	pointer.Set("version", "snap-11")
	pointer.Set("observedAt", observedAt)
	pointer.Set("cities", []index.City{{ID: "ala", Name: "Алматы"}})
	if err := server.Save(pointer); err != nil {
		t.Fatal(err)
	}

	empty := post(preview, context, 200)
	if empty.SessionID != "session-1" || empty.Revision != 3 || empty.CatalogVersion != "snap-11" ||
		empty.Build.Lines == nil || empty.Build.KnownTotalKzt != nil || empty.Build.IncompletePrice {
		t.Fatalf("empty preview: %+v", empty)
	}
	context["catalogVersion"] = "draft-12"
	if changed := post(preview, context, 409); changed.Code != "catalog_changed" || changed.CatalogVersion != "snap-11" {
		t.Fatalf("version conflict: %+v", changed)
	}
	context["catalogVersion"] = "snap-11"
	originalNeeds := context["needs"]
	validUSB := map[string]any{"connector": "A", "minimumMbps": 480, "location": "front", "count": 1, "free": false}
	for _, malformed := range []struct {
		name  string
		field string
		value any
	}{
		{"missing Wi-Fi minimum", "wifi", map[string]any{"integratedOnly": false}},
		{"missing Wi-Fi flag", "wifi", map[string]any{"minimum": nil}},
		{"null Wi-Fi flag", "wifi", map[string]any{"minimum": nil, "integratedOnly": nil}},
		{"missing USB free", "usb", []any{map[string]any{"connector": "A", "minimumMbps": 480, "location": "front", "count": 1}}},
		{"null USB free", "usb", []any{map[string]any{"connector": "A", "minimumMbps": 480, "location": "front", "count": 1, "free": nil}}},
		{"null USB count", "usb", []any{map[string]any{"connector": "A", "minimumMbps": 480, "location": "front", "count": nil, "free": false}}},
		{"null USB entry", "usb", []any{validUSB, nil}},
		{"null game entry", "games", []any{"Game", nil}},
		{"null peripheral entry", "peripherals", []any{nil}},
		{"null USB list", "usb", nil},
		{"null game list", "games", nil},
		{"null peripheral list", "peripherals", nil},
	} {
		t.Log(malformed.name)
		needs := map[string]any{"goal": nil, "budgetKzt": 400000, "games": []string{},
			"resolution": nil, "targetFps": nil, "wifi": nil,
			"usb": []service.USBNeed{}, "peripherals": []string{}, "notes": nil}
		needs[malformed.field] = malformed.value
		edit(map[string]any{"type": "setNeeds", "needs": needs}, 400)
		context["needs"] = needs
		post(preview, context, 400)
		edit(map[string]any{"type": "inspect"}, 400)
		context["needs"] = originalNeeds
	}
	explicitNeeds := service.Needs{Games: []string{}, Peripherals: []string{}, WiFi: &service.WiFiNeed{},
		USB: []service.USBNeed{{Connector: "A", MinimumMbps: 480, Location: "front", Count: 1, Free: false}}}
	updated := edit(map[string]any{"type": "setNeeds", "needs": explicitNeeds}, 200).Build
	context["needs"] = explicitNeeds
	previewed := post(preview, context, 200).Build
	context["needs"] = originalNeeds
	if !reflect.DeepEqual(updated.Needs, explicitNeeds) || !reflect.DeepEqual(previewed.Needs, explicitNeeds) {
		t.Fatalf("explicit false and nullable Wi-Fi minimum must survive: action=%+v preview=%+v", updated.Needs, previewed.Needs)
	}
	memory := add("R1", false).Lines[0].ID
	if got := edit(map[string]any{"type": "add", "sku": "B1", "quantity": 1, "owned": false}, 422).Code; got != "starter_incomplete" {
		t.Fatalf("starter gate: %q", got)
	}
	cpu := add("C1", false).Lines[1].ID
	gpu := add("G1", false).Lines[2].ID
	page := edit(map[string]any{"type": "search", "category": "gpu", "q": "G1", "filters": map[string][]string{"brand": {"Test"}}, "compatibleOnly": true}, 200)
	if page.Revision != 3 || len(page.Page.Items) != 1 || *page.Page.Items[0].PriceKzt != 300000 {
		t.Fatalf("expected published offer in search: %+v", page)
	}
	filtered := map[string]any{"type": "search", "category": "gpu", "compatibleOnly": true, "limit": 1}
	const fixturePath = "/fixture/configurator"
	first := post(fixturePath, map[string]any{"context": context, "action": filtered}, 200).Page
	if len(first.Items) != 1 || first.Items[0].SKU != "G1" || first.NextCursor == nil {
		t.Fatalf("compatibility must filter before pagination: %+v", first)
	}
	filtered["cursor"] = *first.NextCursor
	second := post(fixturePath, map[string]any{"context": context, "action": filtered}, 200).Page
	if len(second.Items) != 1 || second.Items[0].SKU != "G2" {
		t.Fatalf("incorrect continuation after filtered page: %+v", second)
	}
	filtered["compatibleOnly"] = false
	post(fixturePath, map[string]any{"context": context, "action": filtered}, 400)
	filtered["compatibleOnly"] = true
	context["revision"] = 4
	post(fixturePath, map[string]any{"context": context, "action": filtered}, 400)
	context["revision"] = 3
	inspected := edit(map[string]any{"type": "inspect"}, 200).Build
	restored := post(preview, context, 200).Build
	if !reflect.DeepEqual(inspected, restored) || restored.KnownTotalKzt == nil || *restored.KnownTotalKzt != 405000 {
		t.Fatalf("inspect and preview must agree: %+v / %+v", inspected, restored)
	}
	replaced := edit(map[string]any{"type": "replace", "lineId": gpu, "sku": "G2"}, 200).Build
	if replaced.Lines[2].ID != gpu || replaced.Lines[2].SKU != "G2" {
		t.Fatalf("replace changed line identity: %+v", replaced.Lines)
	}
	useLines(replaced)
	twoKits := edit(map[string]any{"type": "setQuantity", "lineId": memory, "quantity": 2}, 200).Build
	if twoKits.Lines[0].Quantity != 2 || *twoKits.KnownTotalKzt != 485000 {
		t.Fatalf("quantity did not recalculate: %+v", twoKits)
	}
	useLines(twoKits)
	owned := edit(map[string]any{"type": "setOwned", "lineId": memory, "owned": true}, 200).Build
	if !owned.Lines[0].Owned || owned.Lines[0].Quantity != 2 || *owned.KnownTotalKzt != 425000 {
		t.Fatalf("ownership did not preserve the line: %+v", owned)
	}
	useLines(owned)
	national := edit(map[string]any{"type": "setCity", "cityId": nil}, 200).Build
	if national.CityID != nil || national.Lines[0].Product.Availability != "national" {
		t.Fatalf("city did not recalculate: %+v", national)
	}
	edit(map[string]any{"type": "setNeeds", "needs": map[string]int64{"budgetKzt": 500000}}, 400)
	edit(map[string]any{"type": "search", "category": "gpu", "filters": map[string]any{"brand": nil}}, 400)
	edit(map[string]any{"type": "search", "category": "gpu", "filters": map[string]any{"brand": []any{nil}}}, 400)
	needs := service.Needs{BudgetKzt: new(int64(500000)), Games: []string{}, USB: []service.USBNeed{}, Peripherals: []string{}}
	budget := edit(map[string]any{"type": "setNeeds", "needs": needs}, 200).Build
	if budget.Needs.Games == nil || budget.Needs.USB == nil || budget.Needs.Peripherals == nil {
		t.Fatalf("empty needs lists must remain arrays: %+v", budget.Needs)
	}
	if budget.OverBudgetKzt == nil || *budget.OverBudgetKzt != 0 || !reflect.DeepEqual(budget.Lines, owned.Lines) {
		t.Fatalf("needs did not recalculate: %+v", budget)
	}

	fullStart := add("B1", false)
	withoutCPU := edit(map[string]any{"type": "remove", "lineId": cpu}, 200).Build
	if len(withoutCPU.Lines) != 3 || withoutCPU.Lines[2].ID != fullStart.Lines[3].ID || withoutCPU.Completed {
		t.Fatalf("remove did not preserve other lines: %+v", withoutCPU)
	}
	useLines(withoutCPU)
	if got := edit(map[string]any{"type": "replace", "lineId": gpu, "sku": "G3"}, 422).Code; got != "not_available" {
		t.Fatalf("unavailable replacement: %q", got)
	}
	context["lines"] = []service.Line{{ID: "own-gpu", SKU: "G3", Quantity: 1, Owned: true}, {ID: "legacy", SKU: "missing", Quantity: 1}}
	context["catalogVersion"] = nil
	if got := edit(map[string]any{"type": "setOwned", "lineId": "own-gpu", "owned": false}, 409).Code; got != "catalog_changed" {
		t.Fatalf("mutation without a catalog version: %q", got)
	}
	context["catalogVersion"] = "snap-11"
	if got := edit(map[string]any{"type": "setOwned", "lineId": "own-gpu", "owned": false}, 422).Code; got != "not_available" {
		t.Fatalf("unavailable purchase: %q", got)
	}
	context["catalogVersion"] = nil
	legacy := post(preview, context, 200).Build
	if len(legacy.Lines) != 2 || !legacy.Lines[0].Owned || legacy.Lines[1].SKU != "missing" ||
		legacy.Lines[1].Product != nil || !legacy.IncompletePrice {
		t.Fatalf("restore lost unavailable or missing lines: %+v", legacy)
	}

	read, err := index.ReadPublished(server)
	if err != nil || read.Version != "snap-11" {
		t.Fatalf("public operations changed the published index: %+v, %v", read, err)
	}
	unchanged, err := query.Search(server, read, query.Criteria{Category: "gpu", CityID: "ala", Limit: 15}, "")
	if err != nil || len(unchanged.Items) != 4 || *unchanged.Items[1].PriceKzt != 300000 {
		t.Fatalf("public operations changed the published products: %+v, %v", unchanged, err)
	}

	var estimates []query.Projection
	for _, category := range query.BaseCategories() {
		projection := product("pilot-"+category, category, 10_000, false)
		projection.EstimateOnly = true
		projection.StockComplete = false
		estimates = append(estimates, projection)
	}
	soldOut := product("pilot-sold-out", "gpu", 9_000, false)
	soldOut.EstimateOnly, soldOut.SoldOut, soldOut.PriceKzt = true, true, nil
	alternative := product("pilot-alternative", "gpu", 15_000, false)
	alternative.EstimateOnly = true
	estimates = append(estimates, soldOut, alternative)
	const pilotVersion = "pilot-13"
	if err := query.StageVersion(server, pilotVersion, estimates); err != nil {
		t.Fatal(err)
	}
	pointer.Set("version", pilotVersion)
	if err := server.Save(pointer); err != nil {
		t.Fatal(err)
	}
	context["catalogVersion"], context["lines"] = pilotVersion, []service.Line{}
	if got := edit(map[string]any{"type": "add", "sku": soldOut.SKU, "quantity": 1, "owned": false}, 422).Code; got != "not_available" {
		t.Fatalf("unavailable pilot purchase: %q", got)
	}
	context["lines"] = []service.Line{{ID: "saved", SKU: soldOut.SKU, Quantity: 1}}
	partial := post(preview, context, 200).Build
	if !partial.IncompletePrice || partial.KnownTotalKzt != nil || partial.Lines[0].Product.Availability != "unavailable" {
		t.Fatalf("unpriced pilot item: %+v", partial)
	}
	context["lines"] = []service.Line{}
	if got := edit(map[string]any{"type": "add", "sku": "pilot-gpu", "quantity": 1, "owned": false}, 422).Code; got != "not_available" {
		t.Fatalf("estimate-only purchase: %q", got)
	}
	context["lines"] = []service.Line{{ID: "saved-estimate", SKU: "pilot-gpu", Quantity: 1}}
	pilot := post(preview, context, 200).Build
	if !pilot.IncompletePrice || pilot.KnownTotalKzt != nil || len(pilot.Lines) != 1 ||
		pilot.Lines[0].Product.Availability != "unknown" || !pilot.Lines[0].Product.EstimateOnly ||
		pilot.Lines[0].Product.PriceKzt == nil || *pilot.Lines[0].Product.PriceKzt != 10_000 {
		t.Fatalf("saved estimate must remain visible outside the purchase total: %+v", pilot)
	}
	if got := edit(map[string]any{"type": "replace", "lineId": pilot.Lines[0].ID, "sku": alternative.SKU}, 422).Code; got != "not_available" {
		t.Fatalf("estimate-only replacement: %q", got)
	}
	context["lines"] = []service.Line{}
	if owned := add("pilot-gpu", true); !owned.Lines[0].Owned {
		t.Fatalf("estimate-only item must remain available as owned: %+v", owned)
	}
	context["lines"] = []service.Line{}
	ownedPilot := add(soldOut.SKU, true)
	if !ownedPilot.Lines[0].Owned || ownedPilot.Lines[0].Product.Availability != "unavailable" {
		t.Fatalf("sold-out offers must remain available as owned: %+v", ownedPilot)
	}
}
