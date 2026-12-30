package configurator

import (
	ctx "context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/build/service"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/query"
)

func TestChatQuotaPersistsAndResets(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CHAT_PER_MINUTE", "1")
	t.Setenv("CHAT_PER_DAY", "2")
	t.Setenv("CHAT_PROVIDER_PER_DAY", "3")
	now := time.Date(2026, 12, 24, 16, 0, 0, 0, time.UTC)
	for _, sample := range []struct {
		user    string
		offset  time.Duration
		blocked bool
	}{
		{"A", 0, false}, {"A", 0, true}, {"A", time.Minute, false}, {"A", 2 * time.Minute, true},
		{"B", time.Minute, false}, {"C", time.Minute, true}, {"C", 3 * time.Hour, false},
	} {
		wait, err := newQuota(dir).reserve(now.Add(sample.offset), sample.user, "127.0.0.1")
		if err != nil || (wait > 0) != sample.blocked {
			t.Fatalf("%v: wait=%d err=%v", sample, wait, err)
		}
	}
}

func TestChatSuggestions(t *testing.T) {
	c := choices{products: map[string]query.Product{}, allowed: map[string]string{}, cheapest: map[string]string{}}
	s := suggestion{Mode: "build", Main: map[string]string{}, Upgrade: map[string]string{"gpu": "upgrade"}, Benefit: "Больше памяти"}
	for _, cat := range query.BaseCategories() {
		c.products[cat] = query.Product{Category: cat, SKU: cat, Selectable: true, PriceKzt: new(int64(10))}
		c.allowed[cat] = cat
		c.cheapest[cat] = cat
		s.Main[cat] = cat
	}
	c.products["upgrade"] = query.Product{Category: "gpu", SKU: "upgrade", Selectable: true, PriceKzt: new(int64(20))}
	c.allowed["upgrade"] = "gpu"
	base := service.Build{Needs: service.Needs{Goal: new("игры"), BudgetKzt: new(int64(80))}}
	_, vs := c.recommend(base, s)
	if len(vs) != 2 || *vs[0].Build.KnownTotalKzt != 80 || *vs[1].Build.OverBudgetKzt != 10 || len(base.Lines) != 0 {
		t.Fatal("incorrect totals or changed original")
	}
	s.Main["gpu"] = "upgrade"
	_, vs = c.recommend(base, s)
	if len(vs) != 1 || *vs[0].Build.KnownTotalKzt != 80 {
		t.Fatal("expected affordable fallback")
	}
	base.Needs.BudgetKzt = new(int64(50))
	_, vs = c.recommend(base, s)
	if len(vs) != 1 || *vs[0].Build.OverBudgetKzt != 30 || vs[0].Groups[0] != "maximum" {
		t.Fatal("over budget must not be presented as main")
	}
	s.Main["gpu"] = "invented"
	if _, vs = c.recommend(base, s); len(vs) > 0 {
		t.Fatal("accepted unknown SKU")
	}
	s.Main["gpu"] = "memory"
	if _, vs = c.recommend(base, s); len(vs) > 0 {
		t.Fatal("accepted wrong category")
	}
	delete(s.Main, "gpu")
	base.Needs.BudgetKzt = new(int64(70))
	base.Lines = service.Resolve([]service.Line{{ID: "mine", SKU: "gpu", Quantity: 1, Owned: true}}, c.products)
	_, vs = c.recommend(base, s)
	if len(vs) != 1 || *vs[0].Build.KnownTotalKzt != 70 || !vs[0].Build.Lines[0].Owned {
		t.Fatal("owned component must remain free and unchanged")
	}
	s.Mode = "replace"
	s.Main = map[string]string{"gpu": "upgrade"}
	if _, vs = c.recommend(base, s); len(vs) > 0 {
		t.Fatal("owned component replaced")
	}
	base.Lines[0].Owned = false
	c.products["upgrade"] = query.Product{Category: "gpu", SKU: "upgrade", Selectable: true}
	if _, vs = c.recommend(base, s); len(vs) > 0 {
		t.Fatal("unpriced component added")
	}
}
func TestProviderFailure(t *testing.T) {
	for _, code := range []int{200, 401, 429, 503} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code); w.Write([]byte("invalid")) }))
		p := provider{base: server.URL, key: "unused", client: server.Client()}
		_, err := p.complete(ctx.Background(), []chatMessage{{Role: "user", Content: "test"}}, nil)
		server.Close()
		if err == nil {
			t.Fatalf("accepted invalid provider response %d", code)
		}
	}
}

func TestCatalogChatToolAndPlainText(t *testing.T) {
	for _, rejectTools := range []bool{false, true} {
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			calls++
			var payload struct {
				Messages       []chatMessage
				Tools          json.RawMessage
				ResponseFormat json.RawMessage `json:"response_format"`
			}
			if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
				t.Error(err)
				writer.WriteHeader(500)
				return
			}
			if len(payload.ResponseFormat) != 0 {
				t.Error("chat is forcing structured output")
			}
			if calls == 1 {
				if len(payload.Tools) == 0 {
					t.Error("missing catalog tools")
				}
				if rejectTools {
					writer.WriteHeader(400)
					return
				}
				io.WriteString(writer, `{"choices":[{"message":{"tool_calls":[{"id":"call-1","type":"function","function":{"name":"preview_build","arguments":"{}"}}]}}]}`)
				return
			}
			if rejectTools {
				if len(payload.Tools) != 0 {
					t.Error("tools still present in fallback")
				}
			} else {
				last := payload.Messages[len(payload.Messages)-1]
				if last.ToolCallID != "call-1" || last.Role != "tool" {
					t.Errorf("missing tool result: %+v", last)
				}
			}
			io.WriteString(writer, `{"choices":[{"message":{"content":"Процессор можно выбрать по сокету."}}]}`)
		}))
		p := provider{base: server.URL, client: server.Client()}
		answer, err := p.runCatalogChat(ctx.Background(), []chatMessage{{Role: "user", Content: "test"}}, &chatCatalog{})
		server.Close()
		if err != nil || answer != "Процессор можно выбрать по сокету." || calls != 2 {
			t.Fatalf("plain response: %q, err=%v, calls=%d", answer, err, calls)
		}
	}
}

func TestCatalogPreviewKeepsUnknownSKUOut(t *testing.T) {
	candidates := choices{products: map[string]query.Product{}, allowed: map[string]string{}, cheapest: map[string]string{}}
	parts := map[string]string{}
	for _, category := range query.BaseCategories() {
		candidates.products[category] = query.Product{Category: category, SKU: category, Selectable: true, PriceKzt: new(int64(10))}
		candidates.allowed[category] = category
		candidates.cheapest[category] = category
		parts[category] = category
	}
	catalog := chatCatalog{candidates: candidates}
	catalog.preview(`{"mode":"build","parts":{"gpu":"invented"},"goal":"игры","budgetKzt":100}`)
	if len(catalog.variants) != 0 {
		t.Fatal("preview exposed unknown SKU")
	}
	payload, _ := json.Marshal(map[string]any{"mode": "build", "parts": parts, "goal": "игры", "budgetKzt": 100})
	catalog.preview(string(payload))
	if len(catalog.variants) != 1 || *catalog.variants[0].Build.KnownTotalKzt != 80 {
		t.Fatal("valid preview did not use server total")
	}
}

func TestCatalogChatDoesNotReturnToolPreamble(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls++
		if calls <= 3 {
			io.WriteString(writer, `{"choices":[{"message":{"content":"Сначала проверю каталог.","tool_calls":[{"id":"call-1","type":"function","function":{"name":"preview_build","arguments":"{}"}}]}}]}`)
			return
		}
		var payload struct {
			Messages []chatMessage
			Tools    json.RawMessage
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Error(err)
			writer.WriteHeader(500)
			return
		}
		last := payload.Messages[len(payload.Messages)-1]
		if last.Role != "user" || last.Content == "" || len(payload.Tools) != 0 {
			t.Error("final turn did not request text only")
		}
		io.WriteString(writer, `{"choices":[{"message":{"content":"Данных для полного состава пока мало."}}]}`)
	}))
	defer server.Close()
	p := provider{base: server.URL, client: server.Client()}
	answer, err := p.runCatalogChat(ctx.Background(), []chatMessage{{Role: "user", Content: "test"}}, &chatCatalog{})
	if err != nil || calls != 4 || answer != "Данных для полного состава пока мало." {
		t.Fatalf("final response: %q, err=%v, calls=%d", answer, err, calls)
	}
}

func TestWholePCFollowUp(t *testing.T) {
	c := choices{products: map[string]query.Product{}, allowed: map[string]string{}, cheapest: map[string]string{}}
	for _, cat := range query.BaseCategories() {
		c.products[cat] = query.Product{SKU: cat, Category: cat, Selectable: true, PriceKzt: new(int64(100000))}
		c.allowed[cat] = cat
		c.cheapest[cat] = cat
	}
	request := "Собери ПК для CS2 за 1 200 000 ₸"
	owned := service.Resolve([]service.Line{{ID: "own", SKU: "gpu", Quantity: 1, Owned: true}}, c.products)
	for _, input := range []chatInput{
		{Message: request},
		{Message: "Собери ПК для CS2 1 200 000 ₸"},
		{Message: "полностью приложи", History: []chatMessage{{Role: "user", Content: request}, {Role: "assistant", Content: "уточните"}}},
	} {
		catalog := chatCatalog{candidates: c, base: service.Build{Lines: owned}}
		var p provider
		answer := p.catalogAnswer(t.Context(), input, &catalog)
		if len(catalog.variants) != 1 {
			t.Fatal(answer)
		}
		b := catalog.variants[0].Build
		if len(b.Lines) != 8 || !b.Lines[0].Owned || *b.KnownTotalKzt != 700000 || *b.Needs.BudgetKzt != 1200000 || *b.Needs.Goal != "CS2" {
			t.Fatal(b)
		}
		catalog.variants = nil
		catalog.preview(`{"mode":"replace","parts":{"cpu":"cpu"}}`)
		if len(catalog.variants) != 1 || len(catalog.variants[0].Build.Lines) != 8 {
			t.Fatal("full request treated as replacement")
		}
	}
	delete(c.cheapest, "cpu")
	delete(c.allowed, "cpu")
	delete(c.products, "cpu")
	catalog := chatCatalog{candidates: c}
	answer := provider{}.catalogAnswer(t.Context(), chatInput{Message: request}, &catalog)
	if len(catalog.variants) != 0 || !strings.Contains(answer, "процессор") {
		t.Fatal(answer)
	}
}
