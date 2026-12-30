package catalog_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/publish"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/import/manufacturers"
	jobs "github.com/ytvee-dev/gaming-setup-configurator-backend/internal/jobs/catalog"
)

func TestCatalogPublishesCanonicalRetailerLinksAndIsolatesConflicts(t *testing.T) {
	server := openServer(t, "")
	at := fixtureTime(t)
	policy := fixturePolicy()
	policy.Sections["memory-extra"] = "memory"
	memory := policy.Profiles[0]
	memory.Category = "memory"
	policy.Profiles = append(policy.Profiles, memory)
	if err := jobs.QueueDaily(server, policy, at); err != nil {
		t.Fatal(err)
	}
	daily := server.claim(t, store.WhiteWind)
	offer := func(section, sku string) map[string]any {
		return fixtureOffer(at, section, "Карточка", sku, "1.0", "ала", "440")
	}
	first, second, third := daily.Sections[0], daily.Sections[1], daily.Sections[2]
	healthyFirst, healthySecond := offer(first, "sku-test"), offer(second, "sku-test")
	const title = "Вентилятор Fixture, 12cm, White"
	healthyFirst["title"], healthySecond["title"] = title, title
	const alternateURL = "https://shop.kz/offer/sku-test/?ref=other-section#specs"
	healthySecond["url"] = alternateURL
	for _, occurrence := range healthySecond["fields"].([]any) {
		occurrence.(map[string]any)["source"] = alternateURL
	}

	linkFirst, linkSecond := offer(first, "sku-link"), offer(second, "sku-link")
	linkSecond["url"] = "https://shop.kz/offer/sku-conflicting-path/"
	categoryFirst, categorySecond := offer(first, "sku-category"), offer(third, "sku-category")
	sharedA, sharedB, sharedC := offer(first, "sku-shared-a"), offer(second, "sku-shared-b"), offer(second, "sku-shared-c")
	sharedA["uid"], sharedB["uid"] = "shared-uid", "shared-uid"
	sharedB["url"], sharedC["url"] = "https://shop.kz/offer/shared-url/?ref=b", "https://shop.kz/offer/shared-url/?ref=c"
	server.retailBatch(t, daily, 1, 4, healthyFirst, linkFirst, categoryFirst, sharedA)
	server.retailBatch(t, daily, 2, 8, healthySecond, linkSecond, sharedB, sharedC)
	cursor := server.retailBatch(t, daily, 3, 9, categorySecond)
	requireStatus(t, server.finish(t, daily, cursor, true, 9, []any{}), http.StatusOK)

	version := finishAndPublishCatalog(t, server, policy, at)
	reader := server.list(t, "ала")
	if reader.Version != version || len(reader.Items) != 1 || reader.Items[0].SKU != "sku-test" ||
		reader.Items[0].URL != "https://shop.kz/offer/sku-test/" || reader.Items[0].Title != title || reader.Items[0].PriceKzt != nil {
		t.Fatalf("unexpected catalog after link canonicalization: %+v", reader)
	}
	national := server.request(t, http.MethodGet, catalogPath+"?category=gpu", nil, false)
	requireStatus(t, national.Code, http.StatusOK)
	var offers readerResult
	if err := json.Unmarshal(national.Body.Bytes(), &offers); err != nil {
		t.Fatal(err)
	}
	if len(offers.Items) != 1 || offers.Items[0].PriceKzt == nil || *offers.Items[0].PriceKzt != 440 {
		t.Fatalf("national price was lost or changed: %s", national.Body)
	}
	want := map[string]string{
		"sku-link": "retailer_link_conflict", "sku-category": "retailer_observation_conflict",
		"sku-shared-a": "retailer_shared_identity", "sku-shared-b": "retailer_shared_identity", "sku-shared-c": "retailer_shared_identity",
	}
	var originals []string
	for _, row := range records(t, server.PocketBase, "catalog_release_passports") {
		var input publish.PassportInput
		if err := row.UnmarshalJSONField("input", &input); err != nil {
			t.Fatal(err)
		}
		sku := row.GetString("sku")
		if sku == "sku-test" {
			if input.Exclusion != "" || !slices.Equal(input.Sections, []string{first, second}) || len(input.RetailerObservations) != 2 {
				t.Fatalf("repeated SKU lost source relations: %+v", input)
			}
			originals = input.RetailerObservations
			continue
		}
		if reason, ok := want[sku]; !ok || input.Exclusion != reason {
			t.Fatalf("unexpected audit reason for %s: %q", sku, input.Exclusion)
		}
		delete(want, sku)
	}
	if len(want) != 0 || len(originals) != 2 {
		t.Fatalf("audit lost exclusions or observations: %v, %v", want, originals)
	}
	originalURLFound := false
	for _, id := range originals {
		observation, err := server.FindRecordById(store.ObservationsCollection, id)
		if err != nil {
			t.Fatal(err)
		}
		var payload struct {
			URL string `json:"url"`
		}
		if err := observation.UnmarshalJSONField("payload", &payload); err != nil {
			t.Fatal(err)
		}
		originalURLFound = originalURLFound || payload.URL == alternateURL
	}
	if !originalURLFound {
		t.Fatal("the source tracking URL was overwritten")
	}
}

func TestCatalogPublishesDeduplicatedRetailerPages(t *testing.T) {
	server := openServer(t, "")
	at := fixtureTime(t)
	policy := fixturePolicy()
	delete(policy.Sections, "gpu-top")
	if err := jobs.QueueDaily(server, policy, at); err != nil {
		t.Fatal(err)
	}
	daily := server.claim(t, store.WhiteWind)
	section := daily.Sections[0]
	duplicate := fixtureOffer(at, section, "Повтор карточки", "sku-repeat", "1.0", "ала", "440")
	duplicate["stocks"] = []any{map[string]any{"cityId": "ала", "quantity": 0, "available": false}}
	first := fixtureOffer(at, section, "Первая страница", "sku-first", "1.0", "ала", "440")
	second := fixtureOffer(at, section, "Вторая страница", "sku-second", "1.0", "ала", "550")
	manifest := strings.Repeat("f", 64)
	c1 := string(marshal(t, map[string]any{
		"v": 1, "manifest": manifest, "section": 0, "page": 2, "lastPage": 2, "count": 2, "previous": strings.Repeat("a", 64),
	}))
	c2 := string(marshal(t, map[string]any{
		"v": 1, "manifest": manifest, "section": 1, "page": 1, "lastPage": 0, "count": 4,
	}))
	server.sendBatch(t, daily, "1-1", c1, fixtureDate, []any{duplicate, first}, []any{})
	server.sendBatch(t, daily, "1-2", c2, fixtureDate, []any{duplicate, second}, []any{
		map[string]any{"code": "stock_unconfirmed", "section": section, "page": 2, "sku": "sku-repeat"},
	})
	requireStatus(t, server.finish(t, daily, c2, true, 4, []any{}), http.StatusOK)
	job, err := server.FindFirstRecordByData(store.JobsCollection, "runId", daily.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if job.GetInt("accepted") != 4 || len(records(t, server.PocketBase, store.ObservationsCollection)) != 3 {
		t.Fatal("T002 did not persist four accepted rows and three unique observations")
	}

	version := finishAndPublishCatalog(t, server, policy, at)
	reader := server.list(t, "ала")
	if reader.Version != version || len(reader.Items) != 3 {
		t.Fatalf("the duplicate prevented publication or created a duplicate projection: %+v", reader)
	}
	for _, product := range reader.Items {
		if product.SKU == "sku-repeat" {
			if product.Availability != "unknown" || product.Selectable {
				t.Fatalf("a stock issue on the duplicate was lost: %+v", product)
			}
		} else if product.Availability != "local" {
			t.Fatalf("an unrelated product lost available stock: %+v", product)
		}
	}
}

func finishAndPublishCatalog(t *testing.T, server fixtureServer, policy publish.Policy, at time.Time) string {
	t.Helper()
	version, err := jobs.Prepare(server, policy, at, manufacturers.VerifiedMissing)
	if err != nil || version != "" {
		t.Fatalf("retailer run did not queue its manufacturer check: %q, %v", version, err)
	}
	official := server.claim(t, store.Manufacturer)
	server.finishManufacturer(t, official, fixtureManufacturer(at, true, time.Time{}), nil)
	version, err = jobs.Prepare(server, policy, at, manufacturers.VerifiedMissing)
	if err != nil || version == "" {
		t.Fatalf("catalog did not prepare: %q, %v", version, err)
	}
	if err := publish.Activate(server, version); err != nil {
		t.Fatal(err)
	}
	return version
}
