package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/build/service"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/query"
)

type latencyTransport func(*http.Request) (*http.Response, error)

func (f latencyTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func BenchmarkChatFinal(b *testing.B) {
	b.Setenv("LLM_PRIMARY_API_KEY", "fixture-key")
	b.Setenv("LLM_PRIMARY_MODEL", "fixture")
	b.Setenv("LLM_PRIMARY_BASE_URL", "https://api.cloud.naint.ru/v1")
	b.Setenv("CHAT_PER_MINUTE", "10000")
	b.Setenv("CHAT_PER_DAY", "10000")
	b.Setenv("CHAT_PROVIDER_PER_DAY", "10000")
	server := New(b.TempDir(), "")
	if err := server.Bootstrap(); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = server.ResetBootstrapState() })
	if err := server.RunAllMigrations(); err != nil {
		b.Fatal(err)
	}
	var products []query.Projection
	at := time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)
	for _, category := range query.BaseCategories() {
		for i := 0; i < 500; i++ {
			sku := fmt.Sprintf("%s-%03d", category, i)
			price := int64(10000 + i*500)
			products = append(products, query.Projection{SKU: sku, Category: category, Title: "Fixture " + sku, URL: "https://store.example/" + sku, ObservedAt: at, PriceKzt: &price, StockComplete: true, CityOffers: []query.CityOffer{{CityID: "ala", PriceKzt: &price}}, Facets: map[string][]string{"brand": {"Fixture"}}, Specs: map[string]string{"Memory Amount": "16 GB", "Dimensions": "100 x 100 mm"}})
		}
	}
	if err := query.StageVersion(server, "fixture", products); err != nil {
		b.Fatal(err)
	}
	collection, err := server.FindCollectionByNameOrId(index.CollectionName)
	if err != nil {
		b.Fatal(err)
	}
	pointer := core.NewRecord(collection)
	pointer.Id = index.PublishedID
	pointer.Set("version", "fixture")
	pointer.Set("observedAt", at)
	pointer.Set("cities", []index.City{{ID: "ala", Name: "Almaty"}})
	if err := server.Save(pointer); err != nil {
		b.Fatal(err)
	}
	router, err := apis.NewRouter(server)
	if err != nil {
		b.Fatal(err)
	}
	if err := server.OnServe().Trigger(&core.ServeEvent{App: server, Router: router}); err != nil {
		b.Fatal(err)
	}
	handler, err := router.BuildMux()
	if err != nil {
		b.Fatal(err)
	}
	defaultTransport := http.DefaultTransport
	defer func() { http.DefaultTransport = defaultTransport }()
	for _, scenario := range []struct {
		name, message, toolArgs string
		lines                   []service.Line
		calls                   int
	}{
		{"build", "Build a PC for CS2 for 400000 kzt", `{"mode":"build","parts":{"gpu":"gpu-000","memory":"memory-000","cpu":"cpu-000","motherboard":"motherboard-000","cooling":"cooling-000","storage":"storage-000","case":"case-000","psu":"psu-000"}}`, []service.Line{}, 3},
		{"replace", "Replace GPU", `{"mode":"replace","parts":{"gpu":"gpu-001"}}`, []service.Line{{ID: "gpu", SKU: "gpu-000", Quantity: 1}}, 3},
		{"outside", "How are you?", "", []service.Line{{ID: "gpu", SKU: "gpu-000", Quantity: 1}}, 1},
	} {
		b.Run(scenario.name, func(b *testing.B) {
			calls := 0
			var providerTime time.Duration
			http.DefaultTransport = latencyTransport(func(r *http.Request) (*http.Response, error) {
				started := time.Now()
				defer func() { providerTime += time.Since(started) }()
				if r.URL.String() != "https://api.cloud.naint.ru/v1/chat/completions" {
					b.Fatalf("unexpected URL %s", r.URL)
				}
				calls++
				time.Sleep(20 * time.Millisecond)
				message := map[string]any{"content": scenario.name}
				if calls == 2 {
					message = map[string]any{"tool_calls": []any{map[string]any{"id": "preview", "type": "function", "function": map[string]string{"name": "preview_build", "arguments": scenario.toolArgs}}}}
				} else if calls == 3 {
					message["content"] = "**Fixture final**"
				}
				body, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": message}}})
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body))}, nil
			})
			payload, _ := json.Marshal(map[string]any{"message": scenario.message, "context": map[string]any{"requestId": "request", "sessionId": "session", "revision": 0, "catalogVersion": "fixture", "cityId": "ala", "lines": scenario.lines, "needs": service.Needs{Goal: new("CS2"), BudgetKzt: new(int64(400000)), Games: []string{}, USB: []service.USBNeed{}, Peripherals: []string{}}}})
			progressTimes := make([]time.Duration, b.N)
			finalTimes := make([]time.Duration, b.N)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				calls = 0
				req := httptest.NewRequest(http.MethodPost, "/api/pilot/chat", bytes.NewReader(payload))
				req.Header.Set("Content-Type", "application/json")
				recorder := &latencyRecorder{ResponseRecorder: httptest.NewRecorder()}
				start := time.Now()
				handler.ServeHTTP(recorder, req)
				finalTimes[i] = time.Since(start)
				if recorder.flushed.IsZero() {
					b.Fatalf("progress not flushed: %d %s", recorder.Code, recorder.Body)
				}
				progressTimes[i] = recorder.flushed.Sub(start)
				var final struct {
					Type     string
					Text     string
					Build    service.Build
					Variants []struct{ Build service.Build }
				}
				decoder := json.NewDecoder(recorder.Body)
				if recorder.Code != 200 || decoder.Decode(&final) != nil || final.Type != "progress" || decoder.Decode(&final) != nil || final.Type != "final" || calls != scenario.calls || final.Build.Needs.BudgetKzt == nil || *final.Build.Needs.BudgetKzt != 400000 {
					b.Fatalf("unexpected %d calls=%d final=%+v body=%s", recorder.Code, calls, final, recorder.Body)
				}
				switch scenario.name {
				case "build":
					if final.Text != "**Fixture final**" || len(final.Variants) != 1 || len(final.Variants[0].Build.Lines) != 8 {
						b.Fatalf("unexpected build: %+v", final)
					}
				case "replace":
					if len(final.Variants) != 1 || len(final.Variants[0].Build.Lines) != 1 ||
						final.Variants[0].Build.Lines[0].SKU != "gpu-001" ||
						len(final.Build.Lines) != 1 || final.Build.Lines[0].SKU != "gpu-000" {
						b.Fatalf("unexpected replacement: %+v", final)
					}
				case "outside":
					if len(final.Variants) != 0 || strings.Contains(final.Text, "16") {
						b.Fatalf("unexpected outside: %+v", final)
					}
				}
			}
			b.StopTimer()
			slices.Sort(progressTimes)
			slices.Sort(finalTimes)
			b.ReportMetric(float64(progressTimes[(b.N-1)/2].Microseconds()), "us-progress-p50")
			b.ReportMetric(float64(finalTimes[(b.N-1)/2].Microseconds()), "us-final-p50")
			b.ReportMetric(float64(finalTimes[b.N-1-(b.N/20)].Microseconds()), "us-final-p95")
			b.ReportMetric(float64(providerTime.Microseconds())/float64(b.N), "us-provider/op")
		})
	}
}

type latencyRecorder struct {
	*httptest.ResponseRecorder
	flushed time.Time
}

func (r *latencyRecorder) Flush() { r.flushed = time.Now(); r.ResponseRecorder.Flush() }
