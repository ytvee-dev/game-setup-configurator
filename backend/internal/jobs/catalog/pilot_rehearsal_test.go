package catalog_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/normalize"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/publish"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/query"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/import/manufacturers"
	jobs "github.com/ytvee-dev/gaming-setup-configurator-backend/internal/jobs/catalog"
)

func TestSyntheticPilotCatalogRefresh(t *testing.T) {
	server := openServer(t, "")
	at := fixtureTime(t)
	categories := []string{"gpu", "memory", "cpu", "motherboard", "cooling", "storage", "case", "psu"}
	policy := fixturePolicy()
	profile := policy.Profiles[0]
	policy.Profiles = nil
	policy.Sections = make(map[string]string)
	policy.Cities = []index.City{{ID: "ala", Name: "Almaty"}, {ID: "ast", Name: "Astana"}}
	for _, category := range categories {
		profile.Category = category
		policy.Profiles = append(policy.Profiles, profile)
		policy.Sections[category] = category
	}

	prepare := func(day time.Time) string {
		t.Helper()
		version, err := jobs.Prepare(server, policy, day, manufacturers.VerifiedMissing)
		if err != nil {
			t.Fatal(err)
		}
		return version
	}
	read := func(version string) map[string]query.Product {
		t.Helper()
		return readSyntheticPilot(t, server, version, categories)
	}
	stage := func(day time.Time, updated bool, fault string) {
		t.Helper()
		if err := jobs.QueueDaily(server, policy, day); err != nil {
			t.Fatal(err)
		}
		daily := server.claim(t, store.WhiteWind)
		offers := make(map[string][]any)
		for i, category := range categories {
			count := 12
			if i < 4 {
				count = 13
			}
			for j := 0; j < count; j++ {
				target, revision := category, "1.0"
				if category == "gpu" && j == 0 {
					switch fault {
					case "missing":
						continue
					case "category":
						target = "memory"
					case "revision":
						revision = ""
					}
				}
				city, price, observed := "ala", "440", at
				if updated && i < 3 {
					city, price, observed = "ast", "490", day
				}
				sku := fmt.Sprintf("fixture-%s-%02d", category, j)
				offer := fixtureOffer(observed, target, sku, sku, revision, city, price)
				offer["stocks"].([]any)[0].(map[string]any)["priceKzt"] = json.Number(price)
				if updated && i < 3 {
					offer["fields"].([]any)[2].(map[string]any)["value"] = "290"
				}
				offers[target] = append(offers[target], offer)
			}
		}
		var count int
		var cursor string
		for i, section := range daily.Sections {
			count += len(offers[section])
			cursor = server.retailBatch(t, daily, i+1, count, offers[section]...)
		}
		requireStatus(t, server.finish(t, daily, cursor, true, count, []any{}), http.StatusOK)
	}

	stage(at, false, "")
	if candidate := prepare(at); candidate != "" {
		t.Fatalf("prepared before manufacturer check: %q", candidate)
	}
	manufacturer := server.claim(t, store.Manufacturer)
	server.finishManufacturer(t, manufacturer, fixtureManufacturer(at, true, time.Time{}), nil)
	baseline := prepare(at)
	if err := publish.Activate(server, baseline); err != nil {
		t.Fatal(err)
	}
	before := read(baseline)
	for i, fault := range []string{"missing", "category", "revision"} {
		day := at.AddDate(0, 0, i+1)
		stage(day, true, fault)
		rejected := prepare(day)
		if err := publish.Activate(server, rejected); !errors.Is(err, publish.ErrIncompleteSnapshot) ||
			!strings.Contains(err.Error(), "fixture-gpu-00") {
			t.Fatalf("%s: activation %v, want incomplete snapshot", fault, err)
		}
		if !reflect.DeepEqual(before, read(baseline)) {
			t.Fatalf("%s: active projection changed", fault)
		}
	}

	day := at.AddDate(0, 0, 4)
	stage(day, true, "")
	version := prepare(day)
	if !reflect.DeepEqual(before, read(baseline)) {
		t.Fatal("prepared projection became visible before activation")
	}
	if err := publish.Activate(server, version); err != nil {
		t.Fatal(err)
	}
	after := read(version)
	var updated, unchanged int
	for sku, old := range before {
		if old.PriceKzt == nil || *old.PriceKzt != 440 || !reflect.DeepEqual(old.Cities, []string{"ala"}) ||
			old.Availability != "delivery" || !old.ObservedAt.Equal(at) {
			t.Fatalf("%s: unexpected baseline price or availability: %+v", sku, old)
		}
		want := old
		switch old.Category {
		case "gpu", "memory", "cpu":
			updated++
			want.PriceKzt = new(int64(490))
			want.Cities = []string{"ast"}
			want.Availability = "local"
			want.ObservedAt = day
		default:
			unchanged++
		}
		if !reflect.DeepEqual(after[sku], want) {
			t.Fatalf("%s: got %+v, want %+v", sku, after[sku], want)
		}
	}
	if updated != 39 || unchanged != 61 {
		t.Fatalf("updated=%d unchanged=%d", updated, unchanged)
	}
	assertSyntheticPilotPassports(t, server, version, after)
	if restored, err := publish.Rollback(server, version); err != nil || restored != baseline {
		t.Fatalf("rollback: %q %v", restored, err)
	}
	if !reflect.DeepEqual(before, read(baseline)) {
		t.Fatal("rollback did not restore all 100 public rows")
	}
	meta := server.request(t, http.MethodGet, catalogPath, nil, false)
	requireStatus(t, meta.Code, http.StatusOK)
	var snapshot struct {
		Version string       `json:"catalogVersion"`
		Cities  []index.City `json:"cities"`
	}
	if err := json.Unmarshal(meta.Body.Bytes(), &snapshot); err != nil ||
		snapshot.Version != baseline || !reflect.DeepEqual(snapshot.Cities, policy.Cities) {
		t.Fatalf("rollback metadata: %s (%v)", meta.Body.String(), err)
	}
}

func assertSyntheticPilotPassports(t *testing.T, server fixtureServer, version string, products map[string]query.Product) {
	t.Helper()
	release, err := server.FindFirstRecordByData("catalog_releases", "version", version)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, row := range records(t, server.PocketBase, "catalog_release_passports") {
		if row.GetString("release") != release.Id {
			continue
		}
		var result normalize.Result
		if err := row.UnmarshalJSONField("result", &result); err != nil {
			t.Fatal(err)
		}
		sku := row.GetString("sku")
		product, found := products[sku]
		if !found || !result.Admitted() || result.Passport.SKU != sku || result.Passport.Category != product.Category ||
			product.ManufacturerCode == nil || *product.ManufacturerCode != "GPU-EXACT" ||
			result.Passport.Model.ManufacturerCode != "GPU-EXACT" || result.Passport.Model.Revision != "1.0" {
			t.Fatalf("unexpected passport identity for %s: %+v", sku, result.Passport.Model)
		}
		assertField(t, result, "power", `220`, normalize.OfficialValue, fixtureDate)
		length := "280"
		if product.Category == "gpu" || product.Category == "memory" || product.Category == "cpu" {
			length = "290"
		}
		assertField(t, result, "length", length, normalize.VerifiedFallback, product.ObservedAt.Format(time.RFC3339))
		count++
	}
	if count != 100 {
		t.Fatalf("verified %d passports, want 100", count)
	}
}

func readSyntheticPilot(t *testing.T, server fixtureServer, version string, categories []string) map[string]query.Product {
	t.Helper()
	all := make(map[string]query.Product)
	for _, category := range categories {
		params := url.Values{"category": {category}, "cityId": {"ast"}, "limit": {"5"}, "catalogVersion": {version}}
		for {
			response := server.request(t, http.MethodGet, catalogPath+"?"+params.Encode(), nil, false)
			requireStatus(t, response.Code, http.StatusOK)
			var page struct {
				readerResult
				NextCursor string `json:"nextCursor"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil || page.Version != version {
				t.Fatalf("catalog page: %s (%v)", response.Body.String(), err)
			}
			for _, product := range page.Items {
				if _, exists := all[product.SKU]; exists {
					t.Fatalf("duplicate SKU %s", product.SKU)
				}
				all[product.SKU] = product
			}
			if page.NextCursor == "" {
				break
			}
			if page.NextCursor == params.Get("cursor") || len(page.Items) == 0 {
				t.Fatal("catalog pagination did not advance")
			}
			params.Set("cursor", page.NextCursor)
		}
	}
	if len(all) != 100 {
		t.Fatalf("read %d catalog rows, want 100", len(all))
	}
	return all
}
