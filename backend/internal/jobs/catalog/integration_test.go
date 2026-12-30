package catalog_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase"
	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/app"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/normalize"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/publish"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/query"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/import/manufacturers"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/import/protocol"
	jobs "github.com/ytvee-dev/gaming-setup-configurator-backend/internal/jobs/catalog"
)

const serviceToken = "fixture-service-token"
const catalogPath = "/api/pilot/catalog"
const fixtureDate = "2026-01-01T00:00:00Z"

func TestCoolingPublicationExposesVerifiedSpecs(t *testing.T) {
	for _, test := range []struct {
		name  string
		specs map[string]string
		price *int64
	}{
		{"air cooler", map[string]string{"Intel sockets": "LGA1851, LGA1700", "AMD sockets": "AM5, AM4", "Fan Airflow": "63,4 CFM", "Fan Rated Voltage": "7 В, 12 В", "Fan Connector": "4 pin, SATA", "Product Dimensions": "132×92×156 mm"}, nil},
		{"liquid cooler", map[string]string{"Intel sockets": "LGA1150, LGA1151, LGA1155", "Fan Airflow": "74.5 CFM", "Fan Rated Voltage": "12 В", "Fan Connector": "4 pin, SATA", "Fan Speed": "1800 RPM"}, new(int64)},
		{"case fan", map[string]string{"Fan Airflow": "58,2 CFM", "Fan Rated Voltage": "5 В, 12 В", "Fan Connector": "4 pin, 3-pin ARGB", "Fan Dimensions": "120×120×25 mm", "Fan Noise": "25 dB(A)"}, new(int64(3990))},
		{"fan kit", map[string]string{"Fan Airflow": "72 CFM", "Fan Rated Voltage": "12 В", "Fan Connector": "4 pin, SATA", "Fan Speed": "2200 RPM"}, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := openServer(t, "")
			at := fixtureTime(t)
			legacy := seedLegacyProduct(t, server.PocketBase, at.Add(-time.Hour), "sku-test", "cooling")
			policy := fixturePolicy()
			policy.Sections = map[string]string{"cooling": "cooling"}
			policy.Profiles[0].Category = "cooling"
			policy.Profiles[0].Fields = nil
			official := fixtureManufacturer(at, true, time.Time{})
			official["status"] = "found"
			document := official["documents"].([]any)[0].(map[string]any)
			document["status"] = "found"
			delete(document, "missing")
			source := official["url"].(string)
			private := map[string]string{"Internal Notes": "private", "P/N": "GPU-EXACT"}
			keys := slices.Sorted(maps.Keys(test.specs))
			keys = append(keys, slices.Sorted(maps.Keys(private))...)
			slices.Reverse(keys)
			var fields []any
			for i, name := range keys {
				value, allowed := test.specs[name]
				if !allowed {
					value = private[name]
				}
				policy.Profiles[0].Fields = append(policy.Profiles[0].Fields, normalize.FieldRule{
					Key: normalize.FieldKey{Name: name}, Manufacturer: &normalize.Selector{Section: "Tech", Name: name}, Required: true,
				})
				entry := field(at, source, i+1, name, value, nil)
				entry["document"] = 1
				fields = append(fields, entry)
			}
			duplicate := field(at, source, len(fields)+1, "Fan Connector", test.specs["Fan Connector"], nil)
			duplicate["document"] = 1
			fields = append(fields, duplicate)
			policy.Profiles[0].Fields = append(policy.Profiles[0].Fields, normalize.FieldRule{
				Key:          normalize.FieldKey{Name: "Fan Connector", Condition: "pump"},
				Manufacturer: &normalize.Selector{Section: "Pump", Name: "Fan Connector"},
			})
			pump := field(at, source, len(fields)+1, "Fan Connector", "pump-only", nil)
			pump["section"], pump["document"] = "Pump", 1
			fields = append(fields, pump)
			official["fields"] = fields
			if err := jobs.QueueDaily(server, policy, at); err != nil {
				t.Fatal(err)
			}
			daily := server.claim(t, store.WhiteWind)
			offer := fixtureOffer(at, "cooling", test.name, "sku-test", "1.0", policy.Cities[0].ID, "440")
			offer["priceKzt"], offer["stocks"] = test.price, []any{}
			offer["fields"] = []any{
				field(at, offer["url"].(string), 1, "Fan Connector", "raw, unpublished", nil),
				field(at, offer["url"].(string), 2, "Internal Note", "retailer-only", nil),
			}
			cursor := server.retailBatch(t, daily, 1, 1, offer)
			if replay := server.retailBatch(t, daily, 1, 1, offer); replay != cursor {
				t.Fatal("retailer replay changed cursor")
			}
			requireStatus(t, server.finish(t, daily, cursor, true, 1, []any{}), http.StatusOK)
			prepare := func() string {
				t.Helper()
				version, err := jobs.Prepare(server, policy, at, manufacturers.VerifiedMissing)
				if err != nil {
					t.Fatal(err)
				}
				return version
			}
			if prepare() != "" {
				t.Fatal("prepared a release before manufacturer verification")
			}
			assignment := server.claim(t, store.Manufacturer)
			server.finishManufacturer(t, assignment, official, nil)
			version := prepare()
			if version == "" || prepare() != version || server.list(t, "old").Version != legacy {
				t.Fatal("preparation changed the public pointer or replay changed the release")
			}
			passport := readResult(t, server.PocketBase, version)
			for name, value := range test.specs {
				assertField(t, passport, name, string(marshal(t, value)), normalize.OfficialValue, fixtureDate)
			}
			if err := publish.Activate(server, version); err != nil {
				t.Fatal(err)
			}
			response := server.request(t, http.MethodGet, catalogPath+"?category=cooling", nil, false)
			requireStatus(t, response.Code, http.StatusOK)
			var result readerResult
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if result.Version != version || len(result.Items) != 1 {
				t.Fatalf("unexpected API response: %s", response.Body)
			}
			got := result.Items[0]
			if !maps.Equal(got.Specs, test.specs) || !bytes.Equal(marshal(t, got.PriceKzt), marshal(t, test.price)) {
				t.Fatalf("public specs = %v, price = %s; want %v, %s", got.Specs, marshal(t, got.PriceKzt), test.specs, marshal(t, test.price))
			}
		})
	}
}

func TestCatalogPublicationRollbackAndReaderIsolation(t *testing.T) {
	server := openServer(t, "")
	at := fixtureTime(t)
	policy := fixturePolicy()
	legacy := seedLegacyProduct(t, server.PocketBase, at.Add(-time.Hour), "sku-test", "gpu")
	if got := server.list(t, "old").Version; got != legacy {
		t.Fatalf("upgrade baseline is %q, want %q", got, legacy)
	}

	parallel(t, func() error { return jobs.QueueDaily(server, policy, at) })
	job := server.claim(t, store.WhiteWind)
	if !slices.Equal(job.Sections, []string{"gpu-extra", "gpu-top"}) {
		t.Fatalf("daily assignment sections: %v", job.Sections)
	}
	offer := fixtureOffer(at, job.Sections[0], "Первый срез", "sku-test", "1.0", "ала", "440")
	first := server.retailBatch(t, job, 1, 1, offer)
	if got := server.finish(t, job, first, false, 1, []any{map[string]any{"code": "pagination_incomplete"}}); got != http.StatusUnprocessableEntity {
		t.Fatalf("incomplete run status %d", got)
	}
	prepare := func(now time.Time, policy publish.Policy) string {
		t.Helper()
		version, err := jobs.Prepare(server, policy, now, manufacturers.VerifiedMissing)
		if err != nil {
			t.Fatal(err)
		}
		return version
	}
	if version := prepare(at, policy); version != "" || server.list(t, "old").Version != legacy {
		t.Fatalf("incomplete retailer import changed the catalog: %q", version)
	}
	if replay := server.retailBatch(t, job, 1, 1, offer); replay != first {
		t.Fatal("replay changed the packet checkpoint")
	}

	secondOffer := fixtureOffer(at, job.Sections[1], "Первый срез", "sku-test", "1.0", "ала", "440")
	second := server.retailBatch(t, job, 2, 3, secondOffer,
		fixtureOffer(at, job.Sections[1], "Другая ревизия", "sku-other", "", "ала", "440"))
	requireStatus(t, server.finish(t, job, second, true, 3, []any{}), http.StatusOK)
	parallel(t, func() error {
		_, err := jobs.Prepare(server, policy, at, manufacturers.VerifiedMissing)
		return err
	})
	official := server.claim(t, store.Manufacturer)
	if !slices.Equal(official.Models, []store.ModelKey{{ManufacturerCode: "GPU-EXACT", Revision: "1.0"}}) {
		t.Fatalf("exact manufacturer assignment: %v", official.Models)
	}
	if server.request(t, http.MethodPost, "/api/internal/claimJob", map[string]any{
		"source": store.Manufacturer, "workerId": "another-worker",
	}, true).Code != http.StatusNoContent {
		t.Fatal("concurrent preparation duplicated an exact manufacturer assignment")
	}
	server.finishManufacturer(t, official, fixtureManufacturer(at, true, time.Time{}), nil)
	version := prepare(at, policy)
	if version == "" || prepare(at, policy) != version {
		t.Fatal("prepared version is missing or unreliable on replay")
	}
	if got := server.list(t, "old"); got.Version != legacy || len(got.Items) != 1 || got.Items[0].SKU != "sku-test" {
		t.Fatalf("a staged catalog leaked to the public reader: %+v", got)
	}
	if got := server.request(t, http.MethodGet, "/api/collections/catalog_release_passports/records", nil, false).Code; got != http.StatusForbidden {
		t.Fatalf("private passport API status %d", got)
	}
	projection, err := server.FindFirstRecordByData("catalog_product_projections", "version", version)
	if err != nil {
		t.Fatal(err)
	}
	for field, replacement := range map[string]string{"sku": "replacement-sku", "category": "cpu"} {
		original := projection.GetString(field)
		projection.Set(field, replacement)
		if err := server.Save(projection); err != nil {
			t.Fatal(err)
		}
		if err := publish.Activate(server, version); !errors.Is(err, publish.ErrIncompleteSnapshot) {
			t.Fatalf("activation with changed %s returned %v", field, err)
		}
		if server.list(t, "old").Version != legacy {
			t.Fatal("incomplete candidate changed the public pointer")
		}
		projection.Set(field, original)
		if err := server.Save(projection); err != nil {
			t.Fatal(err)
		}
	}
	ledgerFailure := errors.New("test failure saving release metadata")
	failed := server.OnRecordUpdate("catalog_releases").BindFunc(func(event *core.RecordEvent) error {
		return ledgerFailure
	})
	err = publish.Activate(server, version)
	server.OnRecordUpdate("catalog_releases").Unbind(failed)
	if !errors.Is(err, ledgerFailure) || server.list(t, "old").Version != legacy {
		t.Fatalf("failed activation changed the pointer: %v", err)
	}
	parallel(t, func() error { return publish.Activate(server, version) })
	before := server.list(t, "ала")
	if before.Version != version || len(before.Items) != 1 || before.Items[0].SKU != "sku-test" ||
		before.Items[0].Availability != "local" || before.Items[0].PriceKzt != nil {
		t.Fatalf("first published catalog %+v", before)
	}
	activeBefore, err := index.ReadPublished(server)
	if err != nil {
		t.Fatal(err)
	}
	firstPassport := readResult(t, server.PocketBase, version)
	assertField(t, firstPassport, "power", `220`, normalize.OfficialValue, fixtureDate)
	assertField(t, firstPassport, "length", `280`, normalize.VerifiedFallback, fixtureDate)
	if firstPassport.Passport.Color == nil || !slices.Equal(firstPassport.Passport.Color.Values, []string{"чёрный"}) ||
		len(firstPassport.Differences) != 1 || firstPassport.Differences[0].WhiteWind.Evidence.Record.Source != store.WhiteWind {
		t.Fatalf("missing field provenance or retailer color: %+v", firstPassport)
	}
	all := records(t, server.PocketBase, store.ObservationsCollection)
	if len(all) != 4 {
		t.Fatalf("replayed batch changed originals, found %d observations", len(all))
	}

	next := at.Add(30 * 24 * time.Hour)
	policy.Cities = []index.City{{ID: "аст", Name: "Астана"}}
	if err := jobs.QueueDaily(server, policy, next); err != nil {
		t.Fatal(err)
	}
	daily := server.claim(t, store.WhiteWind)
	c1 := server.retailBatch(t, daily, 1, 1, fixtureOffer(next, daily.Sections[0], "Второй срез", "sku-test", "1.0", "аст", "490"))
	requireStatus(t, server.finish(t, daily, c1, false, 1, []any{map[string]any{"code": "pagination_incomplete"}}), http.StatusUnprocessableEntity)
	if prepare(next.Add(-time.Second), fixturePolicy()) != "" || server.list(t, "ала").Version != version {
		t.Fatal("aborted second import exposed a partial version")
	}
	c2 := server.retailBatch(t, daily, 2, 1)
	requireStatus(t, server.finish(t, daily, c2, true, 1, []any{}), http.StatusOK)

	if prepare(next.Add(-time.Second), policy) == "" {
		t.Fatal("a check was scheduled too early or previous checked fields are no longer available")
	}
	if got := server.request(t, http.MethodPost, "/api/internal/claimJob",
		map[string]any{"source": store.Manufacturer, "workerId": "worker-manufacturer"}, true).Code; got != http.StatusNoContent {
		t.Fatalf("manufacturer recheck was queued before 30 days: %d", got)
	}
	if prepare(next, policy) != "" {
		t.Fatal("preparation did not wait for the due monthly check")
	}
	recheck := server.claim(t, store.Manufacturer)
	cooldown := next.Add(2 * time.Hour)
	server.finishManufacturer(t, recheck, fixtureManufacturer(next, false, cooldown), &cooldown)
	nextVersion := prepare(next, policy)
	if nextVersion == "" || nextVersion == version {
		t.Fatal("retailer refresh did not prepare the checked catalog")
	}
	assertField(t, readResult(t, server.PocketBase, nextVersion), "power", `220`, normalize.RetainedValue, fixtureDate)
	if server.list(t, "ала").Version != version {
		t.Fatal("reader changed before activation")
	}
	if err := publish.Activate(server, nextVersion); err != nil {
		t.Fatal(err)
	}
	after := server.list(t, "аст")
	if after.Version != nextVersion || len(after.Items) != 1 || after.Items[0].Title != "Второй срез" {
		t.Fatalf("new catalog was not selected atomically: %+v", after)
	}
	path := catalogPath + "?category=gpu&catalogVersion=" + version
	requireStatus(t, server.request(t, http.MethodGet, path, nil, false).Code, http.StatusConflict)
	oldReader, err := query.Search(server, activeBefore, query.Criteria{Category: "gpu", CityID: "ала", Limit: 20}, "")
	if err != nil || len(oldReader.Items) != 1 || oldReader.Items[0].Title != "Первый срез" {
		t.Fatalf("in-flight reader lost the prior immutable projection: %+v, %v", oldReader, err)
	}

	if prepare(next.Add(time.Hour), policy) != "" {
		t.Fatal("same daily run prepared a second publication")
	}
	if got := server.request(t, http.MethodPost, "/api/internal/claimJob",
		map[string]any{"source": store.Manufacturer, "workerId": "worker-manufacturer"}, true).Code; got != http.StatusNoContent {
		t.Fatalf("manufacturer retry started before Retry-After: %d", got)
	}
	prepare(cooldown, policy)
	if retry := server.claim(t, store.Manufacturer); !slices.Equal(retry.Models, official.Models) {
		t.Fatalf("wrong retry assignment after cooldown: %+v", retry)
	}

	command, _, err := server.RootCmd.Find([]string{"catalog-rollback"})
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	command.SetOut(&stdout)
	if err := command.RunE(command, []string{nextVersion}); err != nil || strings.TrimSpace(stdout.String()) != version {
		t.Fatalf("rollback CLI failed: %v, %q", err, stdout.String())
	}
	current, err := index.ReadPublished(server)
	if err != nil || current.Version != version || !slices.Equal(current.Cities, activeBefore.Cities) {
		t.Fatalf("rollback did not restore cities and pointer: %+v, %v", current, err)
	}
	if restored := server.list(t, "ала"); restored.Version != before.Version || restored.Items[0].Title != before.Items[0].Title {
		t.Fatalf("rollback did not restore the old projection: %+v", restored)
	}
	if err := publish.Activate(server, nextVersion); err != nil || server.list(t, "ала").Version != version {
		t.Fatalf("ordinary retry undid operator rollback: %v", err)
	}
	if target, err := publish.Rollback(server, version); err != nil || target != legacy || server.list(t, "old").Version != legacy {
		t.Fatalf("legacy baseline rollback target=%q, err=%v", target, err)
	}
}

func TestCatalogManufacturerCooldownAcrossAssignments(t *testing.T) {
	server := openServer(t, "")
	at := fixtureTime(t)
	legacy := seedLegacy(t, server.PocketBase, at)
	policy := fixturePolicy()
	policy.Profiles[0].AllowedBrands = append(policy.Profiles[0].AllowedBrands, "IndependentFixture")
	stageRetailer := func(day time.Time, offer map[string]any) {
		t.Helper()
		if err := jobs.QueueDaily(server, policy, day); err != nil {
			t.Fatal(err)
		}
		job := server.claim(t, store.WhiteWind)
		server.retailBatch(t, job, 1, 1, offer)
		cursor := server.retailBatch(t, job, 2, 1)
		requireStatus(t, server.finish(t, job, cursor, true, 1, []any{}), http.StatusOK)
	}
	stageRetailer(at, fixtureOffer(at, "gpu-extra", "Прежний источник", "sku-test", "1.0", "ала", "100"))
	if _, err := jobs.Prepare(server, policy, at, manufacturers.VerifiedMissing); err != nil {
		t.Fatal(err)
	}
	job := server.claim(t, store.Manufacturer)
	until := at.Add(48 * time.Hour)
	server.finishManufacturer(t, job, fixtureManufacturer(at, false, until), &until)

	nextDay := at.Add(24 * time.Hour)
	offer := fixtureOffer(nextDay, "gpu-extra", "Новый артикул", "sku-test-new", "2.0", "ала", "100")
	offer["manufacturerCode"], offer["brand"] = "GPU-NEW", "IndependentFixture"
	stageRetailer(nextDay, offer)
	version, err := jobs.Prepare(server, policy, nextDay, manufacturers.VerifiedMissing)
	if err != nil || version != "" || server.list(t, "old").Version != legacy {
		t.Fatalf("cooldown exposed a catalog with an unchecked model: %q %v", version, err)
	}
	response := server.request(t, http.MethodPost, "/api/internal/claimJob",
		map[string]any{"source": store.Manufacturer, "workerId": "worker-manufacturer"}, true)
	requireStatus(t, response.Code, http.StatusNoContent)
	if _, err := jobs.Prepare(server, policy, until, manufacturers.VerifiedMissing); err != nil {
		t.Fatal(err)
	}
	next := server.claim(t, store.Manufacturer)
	if !slices.Equal(next.Models, []store.ModelKey{{ManufacturerCode: "GPU-NEW", Revision: "2.0"}}) {
		t.Fatalf("new model was not queued when the unknown-host cooldown ended: %+v", next)
	}
}

func TestInvalidCatalogInputKeepsPublishedReader(t *testing.T) {
	for _, name := range []string{"missing-coverage", "unknown-city", "unknown-brand", "wrong-manufacturer-variant", "unverified-document"} {
		t.Run(name, func(t *testing.T) {
			server := openServer(t, "")
			at := fixtureTime(t)
			legacy := seedLegacy(t, server.PocketBase, at)
			policy := fixturePolicy()
			if err := jobs.QueueDaily(server, policy, at); err != nil {
				t.Fatal(err)
			}
			daily := server.claim(t, store.WhiteWind)
			offer := fixtureOffer(at, daily.Sections[0], "Кандидат", "sku-test", "1.0", "ала", "440")
			switch name {
			case "unknown-city":
				offer["stocks"] = []any{map[string]any{"cityId": "not-on-the-list", "quantity": 1}}
			case "unknown-brand":
				offer["brand"] = "Непроверенный"
			}
			var cursor string
			if name == "missing-coverage" {
				cursor = string(marshal(t, map[string]any{
					"v": 1, "manifest": strings.Repeat("f", 64), "section": 2, "page": 1, "lastPage": 0, "count": 1,
				}))
				server.sendBatch(t, daily, "1-1", cursor, fixtureDate, []any{offer}, []any{})
			} else {
				server.retailBatch(t, daily, 1, 1, offer)
				cursor = server.retailBatch(t, daily, 2, 1)
			}
			requireStatus(t, server.finish(t, daily, cursor, true, 1, []any{}), http.StatusOK)
			version, err := jobs.Prepare(server, policy, at, manufacturers.VerifiedMissing)
			if name == "wrong-manufacturer-variant" || name == "unverified-document" {
				if err != nil || version != "" {
					t.Fatalf("expected the run to wait for an exact manufacturer check: %q %v", version, err)
				}
				official := server.claim(t, store.Manufacturer)
				outcome := fixtureManufacturer(at, true, time.Time{})
				doc := outcome["documents"].([]any)[0].(map[string]any)
				if name == "wrong-manufacturer-variant" {
					outcome["variant"] = "White"
					doc["identity"].(map[string]any)["variant"] = "White"
				} else {
					delete(doc, "identity")
				}
				server.finishManufacturer(t, official, outcome, nil)
				version, err = jobs.Prepare(server, policy, at, manufacturers.VerifiedMissing)
			}
			if err == nil || version != "" || len(records(t, server.PocketBase, "catalog_releases")) != 0 ||
				server.list(t, "old").Version != legacy {
				t.Fatalf("unqualified catalog input changed the reader: %q %v", version, err)
			}
		})
	}
}

func TestCatalogWithoutSyntheticProfileKeepsExistingReader(t *testing.T) {
	for _, raw := range []string{"", `{"admission":"approved","sections":{"gpu":"gpu"}}`} {
		var path string
		if raw != "" {
			path = filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		server := openServer(t, path)
		legacy := seedLegacy(t, server.PocketBase, fixtureTime(t))
		for _, job := range server.Cron().Jobs() {
			if strings.HasPrefix(job.Id(), "gsc-catalog-") {
				t.Fatal("unconfigured or unapproved schedule was registered")
			}
		}
		if len(records(t, server.PocketBase, store.JobsCollection)) != 0 || server.list(t, "old").Version != legacy {
			t.Fatal("existing reader or closed queue changed without a profile")
		}
	}
}

func TestCatalogSchedulerRegisteredFromConfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, marshal(t, fixturePolicy()), 0o600); err != nil {
		t.Fatal(err)
	}
	server := openServer(t, path)
	var registered []string
	var runPrepare func()
	for _, cronJob := range server.Cron().Jobs() {
		if strings.HasPrefix(cronJob.Id(), "gsc-catalog-") {
			registered = append(registered, cronJob.Id())
		}
		if cronJob.Id() == "gsc-catalog-whitewind" {
			cronJob.Run()
			cronJob.Run()
		}
		if cronJob.Id() == "gsc-catalog-prepare" {
			runPrepare = cronJob.Run
		}
	}
	slices.Sort(registered)
	if !slices.Equal(registered, []string{"gsc-catalog-prepare", "gsc-catalog-whitewind"}) ||
		len(records(t, server.PocketBase, store.JobsCollection)) != 1 {
		t.Fatalf("configured setup did not register two jobs and queue once: %v", registered)
	}
	requireStatus(t, server.request(t, http.MethodGet, catalogPath, nil, false).Code, http.StatusServiceUnavailable)
	at := time.Now().UTC().Truncate(time.Second)
	daily := server.claim(t, store.WhiteWind)
	server.retailBatch(t, daily, 1, 1, fixtureOffer(at, "gpu-extra", "Первый срез", "sku-test", "1.0", "ала", "440"))
	cursor := server.retailBatch(t, daily, 2, 1)
	requireStatus(t, server.finish(t, daily, cursor, true, 1, []any{}), http.StatusOK)
	runPrepare()
	official := server.claim(t, store.Manufacturer)
	server.finishManufacturer(t, official, fixtureManufacturer(at, true, time.Time{}), nil)
	runPrepare()
	first := server.list(t, "ала")
	if first.Version == "" || len(first.Items) != 1 {
		t.Fatalf("configured cron did not activate the first complete catalog: %+v", first)
	}
	if _, err := publish.Rollback(server, first.Version); err == nil || server.list(t, "ала").Version != first.Version {
		t.Fatal("the first publication was rolled back without a preceding snapshot")
	}
}

func TestCatalogPublicationSchemaUpgradesExistingImportDatabase(t *testing.T) {
	server := app.New(t.TempDir(), serviceToken)
	if err := server.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.ResetBootstrapState() })
	if err := server.RunSystemMigrations(); err != nil {
		t.Fatal(err)
	}
	var previous core.MigrationsList
	const releaseMigration = "1797594975_catalog_publication.go"
	const workMigration = "1797594980_catalog_manufacturer_work.go"
	for _, migration := range core.AppMigrations.Items() {
		if migration.File != releaseMigration && migration.File != workMigration {
			previous.Add(migration)
		}
	}
	if _, err := core.NewMigrationsRunner(server, previous).Up(); err != nil {
		t.Fatal(err)
	}
	at := fixtureTime(t)
	old := seedLegacy(t, server, at)
	if err := store.EnqueueJob(server, store.JobAssignment{RunID: "existing-work", Source: store.WhiteWind,
		SchemaVersion: store.SchemaVersion, Sections: []string{"gpu"},
	}); err != nil {
		t.Fatal(err)
	}
	runner := core.NewMigrationsRunner(server, core.AppMigrations)
	for i := range 2 {
		var expected []string
		if i == 0 {
			expected = []string{releaseMigration, workMigration}
		}
		applied, err := runner.Up()
		if err != nil || !slices.Equal(applied, expected) {
			t.Fatalf("migration pass %d: applied=%v, err=%v", i, applied, err)
		}
	}
	active, err := index.ReadPublished(server)
	if err != nil || active.Version != old || len(records(t, server, store.JobsCollection)) != 1 {
		t.Fatalf("upgrade changed existing data: %+v, %v", active, err)
	}
	page, err := query.Search(server, active, query.Criteria{Category: "gpu", Limit: 1}, "")
	if err != nil || len(page.Items) != 1 || page.Items[0].SKU != "legacy-sku" {
		t.Fatalf("upgrade hid the legacy projection: %+v, %v", page, err)
	}
}

type fixtureServer struct {
	*pocketbase.PocketBase
	handler http.Handler
}

func openServer(t *testing.T, config string) fixtureServer {
	t.Helper()
	t.Setenv("GSC_CATALOG_CONFIG", config)
	server := app.NewWithCatalog(t.TempDir(), serviceToken, manufacturers.VerifiedMissing)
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
	handler, err := router.BuildMux()
	if err != nil {
		t.Fatal(err)
	}
	return fixtureServer{server, handler}
}

func (server fixtureServer) request(t *testing.T, method, path string, body any, service bool) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, bytes.NewReader(marshal(t, body)))
	request.Header.Set("Content-Type", "application/json")
	if service {
		request.Header.Set("Authorization", "Bearer "+serviceToken)
	}
	response := httptest.NewRecorder()
	server.handler.ServeHTTP(response, request)
	return response
}

func (server fixtureServer) claim(t *testing.T, source store.Source) store.JobAssignment {
	t.Helper()
	response := server.request(t, http.MethodPost, "/api/internal/claimJob",
		map[string]any{"source": source, "workerId": "worker-" + string(source)}, true)
	if response.Code != http.StatusOK {
		t.Fatalf("claim %s: %d %s", source, response.Code, response.Body)
	}
	var job store.JobAssignment
	if err := json.Unmarshal(response.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	return job
}

func (server fixtureServer) sendBatch(t *testing.T, job store.JobAssignment, id, cursor, at string, items []any, issues []any) {
	t.Helper()
	if items == nil {
		items = []any{}
	}
	packet := marshal(t, map[string]any{
		"runId": job.RunID, "source": job.Source, "schemaVersion": job.SchemaVersion, "batchId": id,
		"cursor": cursor, "observedAt": at, "records": items, "errors": issues,
	})
	digest, err := protocol.PacketChecksum(packet)
	if err != nil {
		t.Fatal(err)
	}
	response := server.request(t, http.MethodPost, "/api/internal/acceptBatch",
		map[string]any{"packet": json.RawMessage(packet), "sha256": digest}, true)
	if response.Code != http.StatusOK {
		t.Fatalf("accept %s: %d %s", id, response.Code, response.Body)
	}
}

func (server fixtureServer) retailBatch(t *testing.T, job store.JobAssignment, section, count int, items ...any) string {
	t.Helper()
	cursor := string(marshal(t, map[string]any{
		"v": 1, "manifest": strings.Repeat("f", 64), "section": section, "page": 1, "lastPage": 0, "count": count,
	}))
	at := fixtureDate
	if len(items) > 0 {
		at = items[0].(map[string]any)["observedAt"].(string)
	}
	server.sendBatch(t, job, fmt.Sprintf("%d-1", section), cursor, at, items, []any{})
	return cursor
}

func (server fixtureServer) finish(t *testing.T, job store.JobAssignment, cursor string, complete bool, count int, issues []any) int {
	t.Helper()
	response := server.request(t, http.MethodPost, "/api/internal/finishJob", map[string]any{
		"runId": job.RunID, "source": job.Source, "schemaVersion": job.SchemaVersion, "cursor": cursor,
		"complete": complete, "count": count, "errors": issues,
	}, true)
	return response.Code
}

func (server fixtureServer) finishManufacturer(t *testing.T, job store.JobAssignment, item map[string]any, until *time.Time) {
	t.Helper()
	issues := []any{}
	if until != nil {
		issues = append(issues, map[string]any{"code": "source_rate_limited", "manufacturerCode": item["manufacturerCode"],
			"revision": item["revision"], "retryNotBefore": until})
	}
	cursor := string(marshal(t, map[string]any{"v": 1, "assignment": strings.Repeat("a", 64), "next": 1}))
	server.sendBatch(t, job, "model-1", cursor, item["observedAt"].(string), []any{item}, issues)
	requireStatus(t, server.finish(t, job, cursor, true, 1, []any{}), http.StatusOK)
}

type readerResult struct {
	Version string          `json:"catalogVersion"`
	Items   []query.Product `json:"items"`
}

func (server fixtureServer) list(t *testing.T, city string) readerResult {
	t.Helper()
	response := server.request(t, http.MethodGet, catalogPath+"?category=gpu&cityId="+city, nil, false)
	if response.Code != http.StatusOK {
		t.Fatalf("read catalog: %d %s", response.Code, response.Body)
	}
	var result readerResult
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func fixtureOffer(at time.Time, section, title, sku, revision, city, price string) map[string]any {
	link := "https://shop.kz/offer/" + sku + "/"
	return map[string]any{
		"sku": sku, "uid": sku, "title": title, "url": link, "category": section, "manufacturerCode": "GPU-EXACT",
		"revision": revision, "brand": "Fixture", "variant": "Black", "observedAt": at.Format(time.RFC3339),
		"priceKzt": json.Number(price), "images": []any{map[string]any{"url": "https://static.shop.kz/upload/gpu.jpg"}},
		"stocks": []any{map[string]any{"cityId": city, "quantity": 2, "available": true, "priceKzt": nil}},
		"fields": []any{field(at, link, 1, "Power", "240", "W"), field(at, link, 2, "Power", "240", "W"),
			field(at, link, 3, "Length", "280", "mm"), field(at, link, 4, "Цвет", "Black", nil)},
	}
}

func fixtureManufacturer(at time.Time, found bool, until time.Time) map[string]any {
	const source = "https://manufacturer.example/gpu-exact"
	item := map[string]any{"manufacturerCode": "GPU-EXACT", "revision": "1.0", "brand": "Fixture", "variant": "Black",
		"url": source, "observedAt": at.Format(time.RFC3339), "fields": []any{}, "status": "unavailable"}
	if found {
		marker := field(at, source, 2, "Length", nil, "mm")
		marker["originalValue"], marker["document"] = "Not specified", 1
		item["status"] = "field_missing"
		item["fields"] = []any{field(at, source, 1, "Power", "220", "W"), marker, field(at, source, 3, "Цвет", "White", nil)}
		item["documents"] = []any{map[string]any{"status": "field_missing", "url": source,
			"identity": map[string]any{"manufacturerCode": "GPU-EXACT", "revision": "1.0", "brand": "Fixture", "variant": "Black", "documentRevision": "doc-1"},
			"missing":  []any{map[string]any{"name": "length", "kind": "marker", "order": 2}}}}
	} else {
		item["documents"] = []any{map[string]any{"status": "unavailable", "retryNotBefore": until}}
	}
	return item
}

func field(at time.Time, source string, order int, name string, value, unit any) map[string]any {
	return map[string]any{"section": "Tech", "name": name, "value": value, "unit": unit, "order": order,
		"source": source, "observedAt": at.Format(time.RFC3339)}
}

func fixturePolicy() publish.Policy {
	power := &normalize.Selector{Section: "Tech", Name: "Power"}
	length := &normalize.Selector{Section: "Tech", Name: "Length"}
	return publish.Policy{Admission: publish.SyntheticAdmission, Sections: map[string]string{"gpu-extra": "gpu", "gpu-top": "gpu"},
		Cities: []index.City{{ID: "ала", Name: "Алматы"}}, Profiles: []normalize.Profile{{
			Category: "gpu", AllowedBrands: []string{"Fixture"}, Fields: []normalize.FieldRule{
				{Key: normalize.FieldKey{Name: "power"}, WhiteWind: power, Manufacturer: power, Unit: "W", Required: true},
				{Key: normalize.FieldKey{Name: "length"}, WhiteWind: length, Manufacturer: length, Unit: "mm", Required: true},
			},
		}},
	}
}

func fixtureTime(t *testing.T) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, fixtureDate)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func seedLegacy(t *testing.T, server *pocketbase.PocketBase, at time.Time) string {
	t.Helper()
	return seedLegacyProduct(t, server, at, "legacy-sku", "gpu")
}

func seedLegacyProduct(t *testing.T, server *pocketbase.PocketBase, at time.Time, sku, category string) string {
	t.Helper()
	const version = "legacy"
	if err := query.StageVersion(server, version, []query.Projection{{
		SKU: sku, Category: category, Title: "Базовый срез", URL: "https://shop.kz/offer/legacy/", ObservedAt: at,
	}}); err != nil {
		t.Fatal(err)
	}
	collection, err := server.FindCollectionByNameOrId(index.CollectionName)
	if err != nil {
		t.Fatal(err)
	}
	record := core.NewRecord(collection)
	record.Id = index.PublishedID
	record.Set("version", version)
	record.Set("observedAt", at)
	record.Set("cities", []index.City{{ID: "old", Name: "Предыдущий город"}})
	if err := server.Save(record); err != nil {
		t.Fatal(err)
	}
	return version
}

func readResult(t *testing.T, server *pocketbase.PocketBase, version string) normalize.Result {
	t.Helper()
	release, err := server.FindFirstRecordByData("catalog_releases", "version", version)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range records(t, server, "catalog_release_passports") {
		if item.GetString("release") == release.Id && item.GetString("sku") == "sku-test" {
			var result normalize.Result
			if err := item.UnmarshalJSONField("result", &result); err != nil {
				t.Fatal(err)
			}
			return result
		}
	}
	t.Fatalf("passport %q is missing", version)
	return normalize.Result{}
}

func assertField(t *testing.T, result normalize.Result, name, data string, reason normalize.SelectionReason, date string) {
	t.Helper()
	for _, field := range result.Passport.Fields {
		if field.Key.Name == name && string(field.Value.Data) == data && field.Reason == reason &&
			field.Value.Evidence.Record.ObservedAt == date {
			return
		}
	}
	t.Fatalf("field %s=%s (%s, %s) missing in %+v", name, data, reason, date, result.Passport.Fields)
}

func records(t *testing.T, server *pocketbase.PocketBase, name string) []*core.Record {
	t.Helper()
	items, err := server.FindRecordsByFilter(name, "", "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func requireStatus(t *testing.T, got, want int) {
	t.Helper()
	if got != want {
		t.Fatalf("status %d, want %d", got, want)
	}
}

func marshal(t *testing.T, body any) []byte {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func parallel(t *testing.T, operation func() error) {
	t.Helper()
	var group sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		group.Go(func() { results <- operation() })
	}
	group.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
}
