package whitewind

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"text/template"
	"time"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/app"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
)

func TestCollectorResumesThroughImportService(t *testing.T) {
	const token = "fixture-service-token"
	current := time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)
	server := app.New(t.TempDir(), token)
	if err := server.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.ResetBootstrapState() })
	if err := server.RunAllMigrations(); err != nil {
		t.Fatal(err)
	}
	if err := store.EnqueueJob(server, store.JobAssignment{
		RunID: "whitewind-fixture", Source: store.WhiteWind, SchemaVersion: store.SchemaVersion,
		Sections: []string{"gpu", "accessories"},
	}); err != nil {
		t.Fatal(err)
	}

	collection, err := server.FindCollectionByNameOrId(index.CollectionName)
	if err != nil {
		t.Fatal(err)
	}
	previous := core.NewRecord(collection)
	previous.Id = index.PublishedID
	previous.Set("version", "previous-snapshot")
	previous.Set("observedAt", current.Add(-time.Hour))
	previous.Set("cities", []index.City{{ID: "ala", Name: "Алматы"}})
	if err := server.Save(previous); err != nil {
		t.Fatal(err)
	}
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

	var accepted atomic.Int32
	var firstBody []byte
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/api/internal/acceptBatch" {
			handler.ServeHTTP(w, req)
			return
		}
		number := accepted.Add(1)
		if number > 2 {
			handler.ServeHTTP(w, req)
			return
		}
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		req.Body = io.NopCloser(bytes.NewReader(raw))
		if number == 1 {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, req)
			if response.Code != http.StatusOK {
				t.Errorf("server did not commit the first packet: %d %s", response.Code, response.Body)
			}
			firstBody = raw
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if !bytes.Equal(firstBody, raw) {
			t.Error("retried packet was not identical to the original body")
		}
		handler.ServeHTTP(w, req)
	}))
	t.Cleanup(api.Close)

	var resumed atomic.Bool
	var firstPages, secondPages atomic.Int32
	var foreignRequests atomic.Int32
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		foreignRequests.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(foreign.Close)
	var invalidNext atomic.Pointer[string]
	foreignNext := foreign.URL + "/offers/videokarty/?PAGEN_2=2"
	invalidNext.Store(&foreignNext)
	shop := fixtureRetailer(t, &resumed, &invalidNext, &firstPages, &secondPages)
	config := Config{
		APIURL: api.URL, Token: token, WorkerID: "fixture-worker",
		Manifest: Manifest{
			Sections: map[string]string{"gpu": shop.URL + "/offers/videokarty/", "accessories": shop.URL + "/offers/aksessuary/"},
			Cities:   map[string]string{"3": "ast", "4": "ala", "5": "shy"},
		},
	}
	var waits []time.Duration
	delay := func(_ context.Context, interval time.Duration) error {
		waits = append(waits, interval)
		return nil
	}
	now := func() time.Time { return current }
	state, err := run(t.Context(), config, now, delay)
	if state != "" || err == nil || !strings.Contains(err.Error(), `section "gpu" page 1`) {
		t.Fatalf("foreign numbered link yielded state=%q, error=%v", state, err)
	}
	job, err := server.FindFirstRecordByData(store.JobsCollection, "runId", "whitewind-fixture")
	if err != nil || job.GetString("state") != "claimed" || job.GetInt("accepted") != 0 ||
		!strings.Contains(job.GetString("finishReport"), `"pagination_incomplete"`) {
		t.Fatalf("unsafe pagination changed the job: %#v, error=%v", job, err)
	}
	if foreignRequests.Load() != 0 {
		t.Fatalf("foreign numbered link was fetched %d times", foreignRequests.Load())
	}
	assertPreviousSnapshot(t, api.URL)

	invalidNext.Store(nil)
	state, err = run(t.Context(), config, now, delay)
	if state != "" || err == nil || !strings.Contains(err.Error(), `section "gpu" page 2`) {
		t.Fatalf("run interrupted on page 2 = %q, %v", state, err)
	}
	if firstPages.Load() != 2 || secondPages.Load() != attempts || accepted.Load() != 2 {
		t.Fatalf("unexpected first run counts: listing=%d page2=%d batch attempts=%d", firstPages.Load(), secondPages.Load(), accepted.Load())
	}
	if !containsDuration(waits, 2*time.Second) {
		t.Fatalf("Retry-After was not respected: %v", waits)
	}
	job, err = server.FindFirstRecordByData(store.JobsCollection, "runId", "whitewind-fixture")
	if err != nil {
		t.Fatal(err)
	}
	if job.GetString("state") != "claimed" || job.GetInt("accepted") != 1 ||
		!strings.Contains(job.GetString("finishReport"), `"pagination_incomplete"`) {
		t.Fatalf("wrong incomplete state: %s (%d) %s", job.GetString("state"), job.GetInt("accepted"), job.GetString("finishReport"))
	}
	assertPreviousSnapshot(t, api.URL)

	resumed.Store(true)
	state, err = run(t.Context(), config, now, delay)
	if state != "staged" || err != nil || firstPages.Load() != 2 || secondPages.Load() != attempts+1 || accepted.Load() != 4 {
		t.Fatalf("resume = %q, %v, listing=%d page2=%d batch attempts=%d", state, err, firstPages.Load(), secondPages.Load(), accepted.Load())
	}
	job, err = server.FindFirstRecordByData(store.JobsCollection, "runId", "whitewind-fixture")
	if err != nil || job.GetString("state") != "staged" || job.GetInt("accepted") != 3 {
		t.Fatalf("the resumed job did not stage once for each accepted row: %#v, %v", job, err)
	}
	state, err = run(t.Context(), config, now, delay)
	if state != "idle" || err != nil {
		t.Fatalf("empty queue = %q, %v", state, err)
	}
	assertPreviousSnapshot(t, api.URL)

	offers, err := server.FindAllRecords(store.OffersCollection)
	if err != nil || len(offers) != 2 {
		t.Fatalf("offers = %d, %v", len(offers), err)
	}
	observations, err := server.FindAllRecords(store.ObservationsCollection)
	if err != nil || len(observations) != 3 {
		t.Fatalf("observations = %d, %v", len(observations), err)
	}
	var gpu, accessories string
	for _, observation := range observations {
		var item record
		if err := observation.UnmarshalJSONField("payload", &item); err != nil {
			t.Fatal(err)
		}
		var wantPrice string
		switch {
		case item.SKU == "0001" && item.Category == "gpu":
			gpu = observation.GetString("offer")
			assertCard(t, item)
			wantPrice = "6591"
		case item.SKU == "0001" && item.Category == "accessories":
			accessories = observation.GetString("offer")
			wantPrice = "0"
		case item.SKU == "0002":
			wantPrice = "null"
			if item.PriceKzt != nil || item.Stocks[0].Quantity != nil {
				t.Fatalf("unknown price or unquantified stock became a number: %#v", item)
			}
		default:
			t.Fatalf("unexpected observation: %s/%s", item.Category, item.SKU)
		}
		var payload map[string]json.RawMessage
		if err := observation.UnmarshalJSONField("payload", &payload); err != nil {
			t.Fatal(err)
		}
		price, present := payload["priceKzt"]
		if !present {
			t.Fatalf("%s/%s: priceKzt key is absent, want %s", item.Category, item.SKU, wantPrice)
		}
		if string(price) != wantPrice {
			t.Fatalf("%s/%s: priceKzt = %s, want %s", item.Category, item.SKU, price, wantPrice)
		}
	}
	if gpu == "" || gpu != accessories {
		t.Fatalf("one SKU in two sections must share one offer: %q, %q", gpu, accessories)
	}
}

func TestCollectorRejectsForeignNextPageAndRedirect(t *testing.T) {
	var foreignRequests atomic.Int32
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		foreignRequests.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(foreign.Close)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/offers/redirect/" {
			http.Redirect(w, request, foreign.URL, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<html><head><link rel="next" href="%s/offers/gpu/?PAGEN_2=2"></head><body data-catalog-empty></body></html>`, foreign.URL)
	}))
	t.Cleanup(source.Close)
	collector := retailer{http: httpClient(), wait: func(context.Context, time.Duration) error { return nil }}
	for _, path := range []string{"/offers/gpu/", "/offers/redirect/"} {
		target, err := parseHTTPURL(source.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := collector.collect(t.Context(), "gpu", target, 1, "2026-12-17T08:00:00Z"); err == nil {
			t.Fatalf("accepted navigation from %s to a foreign origin", path)
		}
	}
	if foreignRequests.Load() != 0 {
		t.Fatalf("collector contacted the foreign origin %d times", foreignRequests.Load())
	}
}

func fixtureRetailer(t *testing.T, resumed *atomic.Bool, invalidNext *atomic.Pointer[string], firstPages, secondPages *atomic.Int32) *httptest.Server {
	t.Helper()
	fixtures, err := template.ParseFiles("testdata/listing.html", "testdata/card.html")
	if err != nil {
		t.Fatal(err)
	}
	shop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "" {
			t.Error("retailer received API credentials")
		}
		data := struct {
			SKU, ID, Price, InvalidNext string
			Next, Previous, Accessories bool
		}{SKU: "0001", ID: "41", Price: "6591"}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		templateName := "listing.html"
		switch request.URL.Path {
		case "/offers/videokarty/":
			if request.URL.Query().Get("PAGEN_2") == "2" {
				secondPages.Add(1)
				if !resumed.Load() {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				data.SKU, data.ID, data.Previous = "0002", "42", true
			} else {
				firstPages.Add(1)
				data.Next = true
				if alternate := invalidNext.Load(); alternate != nil {
					data.InvalidNext = *alternate
				}
			}
		case "/offers/aksessuary/":
			data.Accessories = true
		case "/offer/0001/":
			templateName = "card.html"
			if request.URL.Query().Get("section") == "accessories" {
				data.Price = "0"
			}
		case "/offer/0002/":
			templateName = "card.html"
			data.SKU, data.ID, data.Price = "0002", "42", "null"
		case "/include/ajax.php":
			query := request.URL.Query()
			if query.Get("ib") != "7" || query.Get("section_id") != "9" || query.Get("action") != "getProductStores" {
				t.Errorf("incorrect stock request %v", query)
			}
			w.Header().Set("Content-Type", "application/json")
			switch query.Get("items[0]") {
			case "41":
				fmt.Fprint(w, `{"Code":1,"Stores":[{"ID":41,"Stores":[{"StoreID":100,"StoreLocation":3,"Quantity":0,"PriceKzt":0},{"StoreID":101,"StoreLocation":4,"Quantity":2,"PriceKzt":31000},{"StoreID":102,"StoreLocation":4,"Quantity":"3","PriceKzt":31000},{"StoreID":103,"StoreLocation":99,"Quantity":22}]}]}`)
			case "42":
				fmt.Fprint(w, `{"Code":1,"Stores":[{"ID":42,"Stores":[{"StoreID":101,"StoreLocation":4}]}]}`)
			default:
				t.Errorf("wrong product in stock request: %s", query.Get("items[0]"))
			}
			return
		default:
			t.Errorf("unexpected retailer request %s", request.URL)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := fixtures.ExecuteTemplate(w, templateName, data); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(shop.Close)
	return shop
}

func assertCard(t *testing.T, item record) {
	t.Helper()
	if item.Title != "Вентилятор Fixture, 12cm, White" || item.UID != "00004" || item.Brand != "Тест" || item.Variant != "White" ||
		item.Revision != "R2" || item.ManufacturerCode != "AB-001" || item.PriceKzt == nil || *item.PriceKzt != 6591 ||
		item.Listing.Title != "Краткое название" || !strings.Contains(item.Listing.Text, "Краткий текст выдачи") {
		t.Fatalf("card and listing identity: %#v", item)
	}
	if len(item.Fields) != 17 {
		t.Fatalf("expected all 17 field occurrences: %#v", item.Fields)
	}
	first, second, repeated := item.Fields[0], item.Fields[1], item.Fields[3]
	if first.Section != "Корпус" || repeated.Section != "Упаковка" || first.Name != "Длина" || repeated.Name != first.Name ||
		first.Value != "0" || first.Unit == nil || *first.Unit != "мм" || second.Name != "Неизвестное поле" || second.Value != "—" ||
		repeated.Value != "" || repeated.Unit != nil || item.Fields[8].Value != "нет" || item.Fields[10].Value != "Два" {
		t.Fatalf("repeated, nested or unknown fields changed: %#v", item.Fields)
	}
	if height := item.Fields[7]; height.Name != "Высота, мм" || height.Unit == nil || *height.Unit != "мм" || height.Value != "100" {
		t.Fatalf("raw label or unit outside the glossary span was lost: %#v", height)
	}
	if depth := item.Fields[11]; depth.Name != "Глубина, см" || depth.Unit == nil || *depth.Unit != "мм" || depth.Value != "10" {
		t.Fatalf("explicit unit did not take priority while preserving the raw label: %#v", depth)
	}
	for index, want := range [][2]string{
		{"Воздушный поток", "61,25 CFM"},
		{"Сокет", "LGA1851, AM5"},
		{"Напряжение питания", "7 В, 12 В"},
		{"Коннектор", "4 pin, SATA"},
		{"Рассрочка", "123 ₸ x 12 мес"},
	} {
		field := item.Fields[index+12]
		if field.Name != want[0] || field.Value != want[1] {
			t.Errorf("field %d: got %q = %q, want %q = %q", field.Order, field.Name, field.Value, want[0], want[1])
		}
	}
	for i, field := range item.Fields {
		if field.Order != i+1 || field.ObservedAt != item.ObservedAt || field.Source != item.URL {
			t.Fatalf("field lost its order or provenance: %#v", field)
		}
	}
	if note := item.Fields[2]; !reflect.DeepEqual(note.Items, []string{"Один", "Два"}) ||
		!strings.Contains(note.Value, "Есть примечание\nВторая строка") ||
		!reflect.DeepEqual(note.Links, []string{"https://maker.example/product"}) {
		t.Fatalf("notes, lists or links lost: %#v", note)
	}
	if len(item.Images) != 3 || item.Images[0].Main || !item.Images[1].Main || item.Images[2].Main ||
		!strings.HasSuffix(item.Images[1].URL, "/main.jpg") || item.Images[0].Caption == nil || *item.Images[0].Caption != "Сбоку" ||
		item.Images[0].Width == nil || *item.Images[0].Width != 1024 || item.Images[0].Height == nil || *item.Images[0].Height != 768 {
		t.Fatalf("image order, main image or metadata: %#v", item.Images)
	}
	if len(item.Stocks) != 3 || item.Stocks[0].CityID != "ala" || item.Stocks[0].Quantity == nil || *item.Stocks[0].Quantity != 5 ||
		item.Stocks[1].CityID != "ast" || item.Stocks[1].Quantity == nil || *item.Stocks[1].Quantity != 0 ||
		item.Stocks[2].CityID != "shy" || item.Stocks[2].Quantity != nil {
		t.Fatalf("wrong explicit zero, unknown or positive stock: %#v", item.Stocks)
	}
}

func assertPreviousSnapshot(t *testing.T, origin string) {
	t.Helper()
	response, err := http.Get(origin + "/api/pilot/catalog")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var body struct {
		CatalogVersion string `json:"catalogVersion"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil || response.StatusCode != http.StatusOK || body.CatalogVersion != "previous-snapshot" {
		t.Fatalf("active catalog changed: status=%d body=%#v error=%v", response.StatusCode, body, err)
	}
}

func containsDuration(durations []time.Duration, target time.Duration) bool {
	for _, duration := range durations {
		if duration == target {
			return true
		}
	}
	return false
}
