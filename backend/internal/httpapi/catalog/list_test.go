package catalog_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase"
	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/app"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/query"
)

const productsPath = "/api/pilot/catalog"

var observed = time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)

func TestCatalogPublishedProductsAvailability(t *testing.T) {
	server, handler := newCatalogRoute(t)
	params := url.Values{"category": {"gpu"}, "cityId": {"ala"}, "sort": {"priceAsc"}, "limit": {"15"}}
	unavailable := `{"code":"catalog_unavailable","message":"Каталог ещё не опубликован","retryable":true}`
	assertJSON(t, getProducts(t, handler, params, http.StatusServiceUnavailable), unavailable)

	// The admitted SKUs reproduce the Wiki models and availability examples.
	g1 := fixtureProduct("G1", new(int64(300000)), "ala")
	g3 := fixtureProduct("G3", new(int64(260000)), "ast")
	g3.CityOffers[0].PriceKzt = new(int64(250000))
	g4 := fixtureProduct("G4", new(int64(310000)), "")
	g4.StockComplete = true
	g5 := fixtureProduct("G5", nil, "")
	g6 := fixtureProduct("G6", nil, "ala")
	cpu := fixtureProduct("C1", new(int64(280000)), "ala")
	cpu.Category = "cpu"
	cpu.ManufacturerCode = nil
	cpu.CityOffers[0].PriceKzt = nil
	cpu.Images = []string{"https://store.example/front.jpg", "https://store.example/back.jpg"}
	if err := query.StageVersion(server, "snap-11", []query.Projection{g1, g3, g4, g5, g6, cpu}); err != nil {
		t.Fatal(err)
	}
	assertJSON(t, getProducts(t, handler, params, http.StatusServiceUnavailable), unavailable)
	publishCatalog(t, server, "snap-11")
	if err := query.StageVersion(server, "draft-12", []query.Projection{fixtureProduct("G0", new(int64(1)), "ala")}); err != nil {
		t.Fatal(err)
	}

	params.Set("catalogVersion", "snap-11")
	assertJSON(t, getProducts(t, handler, params, http.StatusOK), `{
		"catalogVersion":"snap-11","observedAt":"2026-12-17T08:00:00Z",
		"items":[
			{"sku":"G3","category":"gpu","title":"Тест G3","manufacturerCode":"CODE-G3","url":"https://store.example/G3","images":[],"priceKzt":260000,"availability":"delivery","cities":["ast"],"observedAt":"2026-12-17T08:00:00Z","selectable":true,"canMarkOwned":true,"reason":null},
			{"sku":"G1","category":"gpu","title":"Тест G1","manufacturerCode":"CODE-G1","url":"https://store.example/G1","images":[],"priceKzt":300000,"availability":"local","cities":["ala"],"observedAt":"2026-12-17T08:00:00Z","selectable":true,"canMarkOwned":true,"reason":null},
			{"sku":"G4","category":"gpu","title":"Тест G4","manufacturerCode":"CODE-G4","url":"https://store.example/G4","images":[],"priceKzt":310000,"availability":"unavailable","cities":[],"observedAt":"2026-12-17T08:00:00Z","selectable":false,"canMarkOwned":true,"reason":"Нет в продаже"},
			{"sku":"G5","category":"gpu","title":"Тест G5","manufacturerCode":"CODE-G5","url":"https://store.example/G5","images":[],"priceKzt":null,"availability":"unknown","cities":[],"observedAt":"2026-12-17T08:00:00Z","selectable":false,"canMarkOwned":true,"reason":"Наличие не подтверждено"},
			{"sku":"G6","category":"gpu","title":"Тест G6","manufacturerCode":"CODE-G6","url":"https://store.example/G6","images":[],"priceKzt":null,"availability":"local","cities":["ala"],"observedAt":"2026-12-17T08:00:00Z","selectable":false,"canMarkOwned":true,"reason":"Цена не подтверждена"}
		],
		"filters":[{"id":"brand","values":["Тест"]}],"nextCursor":null
	}`)

	params.Set("filters", `{"brand":["Тест"]}`)
	params.Set("q", "G1")
	assertJSON(t, getProducts(t, handler, params, http.StatusOK), `{
		"catalogVersion":"snap-11","observedAt":"2026-12-17T08:00:00Z",
		"items":[{"sku":"G1","category":"gpu","title":"Тест G1","manufacturerCode":"CODE-G1","url":"https://store.example/G1","images":[],"priceKzt":300000,"availability":"local","cities":["ala"],"observedAt":"2026-12-17T08:00:00Z","selectable":true,"canMarkOwned":true,"reason":null}],
		"filters":[{"id":"brand","values":["Тест"]}],"nextCursor":null
	}`)
	params.Set("cityId", "ast")
	params.Set("q", "  code-g3 ")
	page := readPage(t, handler, params)
	assertSKUs(t, page, "G3")
	if item := page.Items[0]; item.Availability != "local" || item.PriceKzt == nil || *item.PriceKzt != 250000 {
		t.Fatalf("city switch must use the city offer: %+v", item)
	}
	params.Set("q", "тест g1")
	page = readPage(t, handler, params)
	assertSKUs(t, page, "G1")
	if item := page.Items[0]; item.Availability != "delivery" || !item.Selectable {
		t.Fatalf("city switch must retain eligible delivery: %+v", item)
	}
	params.Del("cityId")
	page = readPage(t, handler, params)
	assertSKUs(t, page, "G1")
	if item := page.Items[0]; item.Availability != "national" || !item.Selectable {
		t.Fatalf("selection without a city must use national stock: %+v", item)
	}

	params.Set("q", "G0")
	assertJSON(t, getProducts(t, handler, params, http.StatusOK), `{
		"catalogVersion":"snap-11","observedAt":"2026-12-17T08:00:00Z",
		"items":[],"filters":[],"nextCursor":null
	}`)
	params.Del("q")
	params.Set("category", "cpu")
	params.Set("cityId", "ala")
	page = readPage(t, handler, params)
	assertSKUs(t, page, "C1")
	if item := page.Items[0]; item.ManufacturerCode != nil || !slices.Equal(item.Images, cpu.Images) {
		t.Fatalf("product details must retain nullable code and photo order: %+v", item)
	}
	if item := page.Items[0]; item.PriceKzt != nil || item.Selectable || !item.CanMarkOwned || item.Reason == nil || *item.Reason != "Цена не подтверждена" {
		t.Fatalf("a general price must not replace an unconfirmed local price: %+v", item)
	}
	available := url.Values{"category": {"gpu"}, "cityId": {"ala"}, "sort": {"priceAsc"}, "limit": {"1"}, "purchasableOnly": {"true"}}
	first := readPage(t, handler, available)
	if first.NextCursor == nil {
		t.Fatal("missing next page")
	}
	available.Set("cursor", *first.NextCursor)
	available.Del("purchasableOnly")
	getProducts(t, handler, available, http.StatusBadRequest)
	available.Del("cursor")
	available.Set("purchasableOnly", "true")
	available.Set("limit", "15")
	assertSKUs(t, readPage(t, handler, available), "G3", "G1")

}

func TestCatalogPaginationPinsVersionAndCriteria(t *testing.T) {
	server, handler := newCatalogRoute(t)
	products := []query.Projection{
		fixtureProduct("S20", new(int64(200)), "ala"),
		fixtureProduct("S40", nil, "ala"),
		fixtureProduct("S30", new(int64(300)), "ala"),
		fixtureProduct("S10", new(int64(200)), "ala"),
		fixtureProduct("S05", new(int64(100)), "ala"),
	}
	products[0].Facets["color"] = []string{"Чёрный"}
	products[3].Facets["color"] = []string{"Белый", "Чёрный"}
	if err := query.StageVersion(server, "snap-10", products); err != nil {
		t.Fatal(err)
	}
	publishCatalog(t, server, "snap-10")

	for _, test := range []struct {
		sort string
		want [][]string
	}{
		{"priceAsc", [][]string{{"S05", "S10"}, {"S20", "S30"}, {"S40"}}},
		{"priceDesc", [][]string{{"S30", "S10"}, {"S20", "S05"}, {"S40"}}},
		{"", [][]string{{"S05", "S10"}, {"S20", "S30"}, {"S40"}}},
	} {
		t.Run("pages "+test.sort, func(t *testing.T) {
			params := url.Values{"category": {"gpu"}, "cityId": {"ala"}, "sort": {test.sort}, "limit": {"2"}}
			for i, want := range test.want {
				page := readPage(t, handler, params)
				assertSKUs(t, page, want...)
				assertCursor(t, page, i < len(test.want)-1)
				if page.NextCursor != nil {
					params.Set("cursor", *page.NextCursor)
					params.Set("catalogVersion", page.CatalogVersion)
				}
			}
		})
	}

	params := url.Values{
		"category": {"gpu"}, "cityId": {"ala"}, "sort": {"priceAsc"}, "limit": {"1"}, "q": {"S"},
		"filters": {`{"color":["Чёрный","Белый","Белый"],"brand":["Тест"]}`},
	}
	page := readPage(t, handler, params)
	assertSKUs(t, page, "S10")
	assertCursor(t, page, true)
	params.Set("cursor", *page.NextCursor)
	params.Set("filters", `{"brand":["Тест"],"color":["Белый","Чёрный"]}`)
	page = readPage(t, handler, params)
	assertSKUs(t, page, "S20")
	assertCursor(t, page, false)
	if want := []query.Facet{{ID: "brand", Values: []string{"Тест"}}, {ID: "color", Values: []string{"Белый", "Чёрный"}}}; !reflect.DeepEqual(page.Filters, want) {
		t.Fatalf("filters = %v, want %v", page.Filters, want)
	}

	for field, value := range map[string]string{
		"category": "cpu",
		"cityId":   "ast",
		"sort":     "priceDesc",
		"limit":    "2",
		"q":        "S10",
		"filters":  `{"color":["Белый"]}`,
		"cursor":   "invalid",
	} {
		t.Run("reject changed "+field, func(t *testing.T) {
			original := params.Get(field)
			params.Set(field, value)
			defer params.Set(field, original)
			want := `{"code":"invalid_request","message":"Проверьте параметры каталога","retryable":false,"field":"cursor"}`
			assertJSON(t, getProducts(t, handler, params, http.StatusBadRequest), want)
		})
	}

	if err := query.StageVersion(server, "snap-11", []query.Projection{fixtureProduct("NEW", nil, "ast")}); err != nil {
		t.Fatal(err)
	}
	assertSKUs(t, readPage(t, handler, params), "S20")
	publishCatalog(t, server, "snap-11")
	changed := `{"code":"catalog_changed","message":"Обновите каталог","retryable":true,"catalogVersion":"snap-11"}`
	assertJSON(t, getProducts(t, handler, params, http.StatusConflict), changed)
	expiredExample := url.Values{"category": {"gpu"}, "cursor": {"page-2"}, "catalogVersion": {"snap-10"}}
	assertJSON(t, getProducts(t, handler, expiredExample, http.StatusConflict), changed)
	assertSKUs(t, readPage(t, handler, url.Values{"category": {"gpu"}}), "NEW")
	publishCatalog(t, server, "snap-10")
	assertSKUs(t, readPage(t, handler, params), "S20")
}

func TestCatalogProjectionStagesAtomicallyAndStaysPrivate(t *testing.T) {
	server, handler := newCatalogRoute(t)
	current := fixtureProduct("CURRENT", new(int64(100)), "ala")
	if err := query.StageVersion(server, "snap-current", []query.Projection{current}); err != nil {
		t.Fatal(err)
	}
	publishCatalog(t, server, "snap-current")
	params := url.Values{"category": {"gpu"}}
	if err := query.StageVersion(server, "draft-empty", nil); err == nil {
		t.Fatal("empty version staged")
	}
	next := fixtureProduct("NEXT", new(int64(200)), "ast")
	if err := query.StageVersion(server, "snap-current", []query.Projection{next}); !errors.Is(err, query.ErrVersionExists) {
		t.Fatalf("editing the published projection: %v", err)
	}

	// A write failure after the first row also rolls back the first row.
	tooLong := fixtureProduct("INVALID", nil, "")
	tooLong.SKU = strings.Repeat("x", 6000)
	if err := query.StageVersion(server, "draft-broken", []query.Projection{next, tooLong}); err == nil {
		t.Fatal("invalid projection staged")
	}
	assertSKUs(t, readPage(t, handler, params), "CURRENT")
	cancel := errors.New("cancel after staging")
	if err := server.RunInTransaction(func(tx core.App) error {
		if err := query.StageVersion(tx, "draft-broken", []query.Projection{next}); err != nil {
			return err
		}
		if err := savePointer(tx, "draft-broken"); err != nil {
			return err
		}
		return cancel
	}); !errors.Is(err, cancel) {
		t.Fatalf("rollback failed: %v", err)
	}
	assertSKUs(t, readPage(t, handler, params), "CURRENT")

	if err := query.StageVersion(server, "draft-broken", []query.Projection{next}); err != nil {
		t.Fatalf("retry rolled-back version: %v", err)
	}
	if err := query.StageVersion(server, "draft-broken", []query.Projection{current}); !errors.Is(err, query.ErrVersionExists) {
		t.Fatalf("editing a staging projection: %v", err)
	}
	assertSKUs(t, readPage(t, handler, params), "CURRENT")

	const records = "/api/collections/catalog_product_projections/records"
	staged, err := server.FindFirstRecordByData("catalog_product_projections", "version", "draft-broken")
	if err != nil {
		t.Fatal(err)
	}
	published, err := server.FindFirstRecordByData("catalog_product_projections", "version", "snap-current")
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct{ method, path string }{
		{http.MethodGet, records},
		{http.MethodGet, records + "/" + staged.Id},
		{http.MethodGet, records + "/" + published.Id},
		{http.MethodPost, records},
		{http.MethodPatch, records + "/" + published.Id},
		{http.MethodDelete, records + "/" + staged.Id},
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(check.method, check.path, nil))
		if response.Code != http.StatusForbidden {
			t.Errorf("%s %s = %d, want 403", check.method, check.path, response.Code)
		}
	}
}

func TestCatalogConcurrentStagingKeepsOneProjection(t *testing.T) {
	server, handler := newCatalogRoute(t)
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, sku := range []string{"FIRST", "SECOND"} {
		go func() {
			<-start
			results <- query.StageVersion(server, "snap-11", []query.Projection{fixtureProduct(sku, nil, "ala")})
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, query.ErrVersionExists) {
		t.Fatalf("concurrent writes returned %v and %v; want one success and one existing version", first, second)
	}
	publishCatalog(t, server, "snap-11")
	page := readPage(t, handler, url.Values{"category": {"gpu"}})
	if len(page.Items) != 1 {
		t.Fatalf("concurrent writes mixed projections: %v", page.Items)
	}
}

func TestCatalogProjectionMigrationPreservesExistingIndex(t *testing.T) {
	server := newCatalogServer(t)
	if err := server.RunSystemMigrations(); err != nil {
		t.Fatal(err)
	}
	var previous core.MigrationsList
	for _, migration := range core.AppMigrations.Items() {
		if migration.File != "1797594950_catalog_product_projections.go" {
			previous.Add(migration)
		}
	}
	if _, err := core.NewMigrationsRunner(server, previous).Up(); err != nil {
		t.Fatal(err)
	}
	publishCatalog(t, server, "legacy")
	handler := catalogHandler(t, server)
	before := getProducts(t, handler, nil, http.StatusOK)

	if err := server.RunAllMigrations(); err != nil {
		t.Fatal(err)
	}
	if after := getProducts(t, handler, nil, http.StatusOK); string(before) != string(after) {
		t.Fatalf("entry changed during migration: %s, want %s", after, before)
	}
	assertJSON(t, getProducts(t, handler, url.Values{"category": {"gpu"}}, http.StatusOK),
		`{"catalogVersion":"legacy","observedAt":"2026-12-17T08:00:00Z","items":[],"filters":[],"nextCursor":null}`)
}

func TestCatalogRejectsUnsafeProjectionURLs(t *testing.T) {
	server, _ := newCatalogRoute(t)
	for _, raw := range []string{"http://example.test/a", "//example.test/a", "javascript:alert(1)", "https://demo:secret@example.test/a", "https:/a"} {
		t.Run(raw, func(t *testing.T) {
			product := fixtureProduct("P1", nil, "ala")
			original := product.URL
			product.URL = raw
			if err := query.StageVersion(server, "draft-product-url", []query.Projection{product}); err == nil {
				t.Fatal("accepted unsafe product URL")
			}
			product.URL = original
			product.Images = []string{raw}
			if err := query.StageVersion(server, "draft-image-url", []query.Projection{product}); err == nil {
				t.Fatal("accepted unsafe image URL")
			}
		})
	}
}

func TestCatalogRejectsInvalidParameters(t *testing.T) {
	server, handler := newCatalogRoute(t)
	publishCatalog(t, server, "snap-11")

	for _, test := range []struct {
		field, value string
		status       int
	}{
		{"category", "nonexistent", http.StatusUnprocessableEntity},
		{"cityId", "missing", http.StatusUnprocessableEntity},
		{"sort", "price", http.StatusBadRequest},
		{"limit", "0", http.StatusBadRequest},
		{"limit", "1.5", http.StatusBadRequest},
		{"filters", `["Тест"]`, http.StatusBadRequest},
		{"filters", `{"brand":[null]}`, http.StatusBadRequest},
	} {
		t.Run(test.field+"="+test.value, func(t *testing.T) {
			params := url.Values{"category": {"gpu"}}
			params.Set(test.field, test.value)
			want := `{"code":"invalid_request","message":"Проверьте параметры каталога","retryable":false,"field":"` + test.field + `"}`
			assertJSON(t, getProducts(t, handler, params, test.status), want)
		})
	}
}

func newCatalogRoute(t *testing.T) (*pocketbase.PocketBase, http.Handler) {
	t.Helper()
	server := newCatalogServer(t)
	if err := server.RunAllMigrations(); err != nil {
		t.Fatal(err)
	}
	return server, catalogHandler(t, server)
}

func newCatalogServer(t *testing.T) *pocketbase.PocketBase {
	t.Helper()
	server := app.New(t.TempDir(), "")
	if err := server.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.ResetBootstrapState() })
	return server
}

func catalogHandler(t *testing.T, server *pocketbase.PocketBase) http.Handler {
	t.Helper()
	router, err := apis.NewRouter(server)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.OnServe().Trigger(&core.ServeEvent{App: server, Router: router}); err != nil {
		t.Fatal(err)
	}
	handler, err := router.BuildMux()
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func getProducts(t *testing.T, handler http.Handler, params url.Values, status int) []byte {
	t.Helper()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, productsPath+"?"+params.Encode(), nil))
	if response.Code != status {
		t.Fatalf("%s: status = %d, want %d, response: %s", params.Encode(), response.Code, status, response.Body)
	}
	return response.Body.Bytes()
}

func assertJSON(t *testing.T, body []byte, example string) {
	t.Helper()
	var got, want map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(example), &want); err != nil {
		t.Fatal(err)
	}
	if want["code"] != nil {
		id, ok := got["requestId"].(string)
		if !ok || id == "" {
			t.Fatalf("missing requestId: %s", body)
		}
		want["requestId"] = id
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("response = %s, want %s", body, example)
	}
}

type catalogPage struct {
	CatalogVersion string          `json:"catalogVersion"`
	Items          []query.Product `json:"items"`
	Filters        []query.Facet   `json:"filters"`
	NextCursor     *string         `json:"nextCursor"`
}

func readPage(t *testing.T, handler http.Handler, params url.Values) catalogPage {
	t.Helper()
	var page catalogPage
	if err := json.Unmarshal(getProducts(t, handler, params, http.StatusOK), &page); err != nil {
		t.Fatal(err)
	}
	return page
}

func assertSKUs(t *testing.T, page catalogPage, want ...string) {
	t.Helper()
	got := make([]string, 0, len(page.Items))
	for _, item := range page.Items {
		got = append(got, item.SKU)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("SKUs = %v, want %v", got, want)
	}
}

func assertCursor(t *testing.T, page catalogPage, want bool) {
	t.Helper()
	if present := page.NextCursor != nil && *page.NextCursor != ""; present != want {
		t.Fatalf("cursor present = %t, want %t", present, want)
	}
}

func fixtureProduct(sku string, price *int64, city string) query.Projection {
	product := query.Projection{
		SKU: sku, Category: "gpu", Title: "Тест " + sku, ManufacturerCode: new("CODE-" + sku),
		URL: "https://store.example/" + sku, PriceKzt: price, ObservedAt: observed,
		Facets: map[string][]string{"brand": {"Тест"}},
	}
	if city != "" {
		product.CityOffers = []query.CityOffer{{CityID: city, PriceKzt: price}}
	}
	return product
}

func publishCatalog(t *testing.T, app core.App, version string) {
	t.Helper()
	if err := savePointer(app, version); err != nil {
		t.Fatal(err)
	}
}

func savePointer(app core.App, version string) error {
	record, err := app.FindRecordById(index.CollectionName, index.PublishedID)
	if errors.Is(err, sql.ErrNoRows) {
		collection, findErr := app.FindCollectionByNameOrId(index.CollectionName)
		if findErr != nil {
			return findErr
		}
		record = core.NewRecord(collection)
		record.Id = index.PublishedID
	} else if err != nil {
		return err
	}
	record.Set("version", version)
	record.Set("observedAt", observed)
	record.Set("cities", []index.City{{ID: "ala", Name: "Алматы"}, {ID: "ast", Name: "Астана"}})
	return app.Save(record)
}
