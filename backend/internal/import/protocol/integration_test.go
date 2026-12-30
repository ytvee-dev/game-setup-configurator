package protocol_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/pocketbase/pocketbase"
	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/app"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/import/protocol"
)

const serviceToken = "test-import-service-token"

type importServer struct {
	*pocketbase.PocketBase
	handler http.Handler
}

func openImportServer(t *testing.T, dir string) importServer {
	t.Helper()
	server := app.New(dir, serviceToken)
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
	return importServer{PocketBase: server, handler: handler}
}

func (server importServer) send(method, path, token string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res := httptest.NewRecorder()
	server.handler.ServeHTTP(res, req)
	return res
}

func (server importServer) call(operation string, body []byte) *httptest.ResponseRecorder {
	return server.send(http.MethodPost, "/api/internal/"+operation, serviceToken, body)
}

func assertStatus(t *testing.T, res *httptest.ResponseRecorder, status int) {
	t.Helper()
	if res.Code != status {
		t.Fatalf("status = %d, want %d, body: %s", res.Code, status, res.Body)
	}
}

func assertBody(t *testing.T, res *httptest.ResponseRecorder, expected json.RawMessage) {
	t.Helper()
	var actual, want map[string]any
	if err := json.Unmarshal(res.Body.Bytes(), &actual); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(expected, &want); err != nil {
		t.Fatal(err)
	}
	if _, ok := want["requestId"]; ok {
		requestID, ok := actual["requestId"].(string)
		if !ok || requestID == "" {
			t.Fatal("missing requestId")
		}
		want["requestId"] = requestID
	}
	if !reflect.DeepEqual(actual, want) {
		t.Fatalf("body = %v, want %v", actual, want)
	}
}

type example struct {
	Key       string          `json:"key"`
	Operation string          `json:"operation"`
	Request   json.RawMessage `json:"request"`
	Status    int             `json:"status"`
	Response  json.RawMessage `json:"response"`
}

func readExamples(t *testing.T) map[string]example {
	t.Helper()
	// Import examples from Wiki 2bb8d33a80e76fafdbe6b1df77f766fee64f31d0, with the access case exercised separately.
	raw, err := os.ReadFile("testdata/import.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []example
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	examples := make(map[string]example, len(rows))
	for _, row := range rows {
		examples[row.Key] = row
	}
	return examples
}

func enqueueRetail(t *testing.T, server importServer, runID string) {
	t.Helper()
	err := store.EnqueueJob(server.PocketBase, store.JobAssignment{
		RunID: runID, Source: store.WhiteWind, SchemaVersion: 1, Sections: []string{"gpu"},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func records(t *testing.T, server importServer, collection string, count int) []*core.Record {
	t.Helper()
	rows, err := server.FindAllRecords(collection)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != count {
		t.Fatalf("%s count = %d, want %d", collection, len(rows), count)
	}
	return rows
}

func savePreviousSnapshot(t *testing.T, server importServer) string {
	t.Helper()
	collection, err := server.FindCollectionByNameOrId(index.CollectionName)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := core.NewRecord(collection)
	snapshot.Id = index.PublishedID
	snapshot.Set("version", "snap-11")
	snapshot.Set("observedAt", "2026-12-17T08:00:00Z")
	snapshot.Set("cities", []index.City{{ID: "ala", Name: "Алматы"}})
	if err := server.Save(snapshot); err != nil {
		t.Fatal(err)
	}
	return publicCatalog(t, server)
}

func publicCatalog(t *testing.T, server importServer) string {
	t.Helper()
	public := server.send(http.MethodGet, "/api/pilot/catalog", "", nil)
	assertStatus(t, public, http.StatusOK)
	if !bytes.Contains(public.Body.Bytes(), []byte(`"catalogVersion":"snap-11"`)) {
		t.Fatalf("wrong public version: %s", public.Body)
	}
	return public.Body.String()
}

func TestImportServiceWikiExamples(t *testing.T) {
	examples := readExamples(t)
	server := openImportServer(t, t.TempDir())
	previous := savePreviousSnapshot(t, server)
	run := func(key string) *httptest.ResponseRecorder {
		t.Helper()
		entry, ok := examples[key]
		if !ok {
			t.Fatalf("missing example %s", key)
		}
		response := server.call(entry.Operation, entry.Request)
		assertStatus(t, response, entry.Status)
		assertBody(t, response, entry.Response)
		return response
	}

	claim := examples["claim"].Request
	assertStatus(t, server.call("claimJob", claim), http.StatusNoContent)
	enqueueRetail(t, server, "run-1")
	if err := store.EnqueueJob(server.PocketBase, store.JobAssignment{
		RunID: "run-2", Source: store.Manufacturer, SchemaVersion: 1,
		Models: []store.ModelKey{{ManufacturerCode: "CODE-G1", Revision: "1.0"}},
	}); err != nil {
		t.Fatal(err)
	}
	for _, operation := range []string{"claimJob", "acceptBatch", "finishJob"} {
		for _, token := range []string{"", "wrong-token"} {
			res := server.send(http.MethodPost, "/api/internal/"+operation, token, []byte(`{}`))
			assertStatus(t, res, http.StatusUnauthorized)
		}
	}
	run("claim")
	run("claim-manufacturer")

	wrongSource := bytes.Replace(examples["finish"].Request, []byte("whiteWind"), []byte("manufacturer"), 1)
	denied := server.call("finishJob", wrongSource)
	assertStatus(t, denied, http.StatusForbidden)
	assertBody(t, denied, json.RawMessage(`{"requestId":"generated","code":"forbidden","message":"Запуск назначен другому источнику","retryable":false}`))

	badChecksum := bytes.Replace(examples["whiteWind"].Request, []byte("6656"), []byte("ffff"), 1)
	assertStatus(t, server.call("acceptBatch", badChecksum), http.StatusBadRequest)
	records(t, server, store.BatchesCollection, 0)

	run("whiteWind")
	run("whiteWind")
	run("duplicate")
	run("manufacturer")
	run("broken")
	if publicCatalog(t, server) != previous {
		t.Fatal("incomplete import changed published catalog")
	}
	run("finish")
	run("finish")
	run("whiteWind")
	if publicCatalog(t, server) != previous {
		t.Fatal("staged import changed published catalog")
	}
	records(t, server, store.BatchesCollection, 2)
	jobs := records(t, server, store.JobsCollection, 2)
	offers := records(t, server, store.OffersCollection, 1)
	models := records(t, server, store.ModelsCollection, 2)
	observations := records(t, server, store.ObservationsCollection, 2)
	for _, model := range models {
		if model.GetString("manufacturerCode") != "CODE-G1" || model.GetString("revision") != "1.0" {
			t.Fatalf("wrong exact model key in %s", model.Id)
		}
	}
	var offersSeen int
	for _, observation := range observations {
		switch source := observation.GetString("source"); source {
		case "whiteWind":
			offersSeen++
			if observation.GetString("offer") != offers[0].Id || observation.GetString("model") == "" {
				t.Fatal("retail observation lacks offer or model reference")
			}
			assertRawRetailObservation(t, observation)
		case "manufacturer":
			if observation.GetString("offer") != "" || observation.GetString("model") == "" {
				t.Fatal("manufacturer observation has the wrong links")
			}
			if !strings.Contains(observation.GetString("payload"), `"value":"305"`) {
				t.Fatal("manufacturer value was lost")
			}
		default:
			t.Fatalf("unexpected observation source %s", source)
		}
	}
	if offersSeen != 1 {
		t.Fatal("retail observation was lost or duplicated")
	}
	for _, row := range []*core.Record{jobs[0], offers[0], models[0], observations[0]} {
		path := "/api/collections/" + row.Collection().Name + "/records"
		assertStatus(t, server.send(http.MethodGet, path, serviceToken, nil), http.StatusForbidden)
		assertStatus(t, server.send(http.MethodPost, path, "", []byte(`{}`)), http.StatusForbidden)
		for _, method := range []string{http.MethodGet, http.MethodPatch, http.MethodDelete} {
			assertStatus(t, server.send(method, path+"/"+row.Id, "", nil), http.StatusForbidden)
		}
	}
	assertStatus(t, server.send(http.MethodGet, "/api/collections/"+store.BatchesCollection+"/records", "", nil), http.StatusForbidden)
}

func assertRawRetailObservation(t *testing.T, observation *core.Record) {
	t.Helper()
	var payload struct {
		UID    string `json:"uid"`
		Fields []struct {
			Section string `json:"section"`
			Order   int    `json:"order"`
			Name    string `json:"name"`
			Value   string `json:"value"`
		} `json:"fields"`
		Images []map[string]any `json:"images"`
		Stocks []map[string]any `json:"stocks"`
	}
	if err := observation.UnmarshalJSONField("payload", &payload); err != nil {
		t.Fatal(err)
	}
	fields := payload.Fields
	if payload.UID != "00001" || len(fields) != 2 || fields[0].Name != fields[1].Name ||
		fields[0].Section != "Корпус" || fields[0].Order != 1 || fields[0].Value != "300" ||
		fields[1].Section != "Упаковка" || fields[1].Order != 2 || fields[1].Value != "350" {
		t.Fatalf("raw fields differ: %v", fields)
	}
	if len(payload.Images) != 1 || payload.Images[0]["main"] != true || payload.Images[0]["caption"] != nil ||
		len(payload.Stocks) != 1 || payload.Stocks[0]["cityId"] != "ala" {
		t.Fatalf("wrong images or availability: %v, %v", payload.Images, payload.Stocks)
	}
}

func TestImportServiceConcurrentRetryAndResume(t *testing.T) {
	examples := readExamples(t)
	dir := t.TempDir()
	server := openImportServer(t, dir)
	claimRequest := examples["claim"].Request
	enqueueRetail(t, server, "run-1")

	claims := simultaneous(func(i int) *httptest.ResponseRecorder {
		body := claimRequest
		if i == 1 {
			body = []byte(`{"source":"whiteWind","workerId":"w3"}`)
		}
		return server.call("claimJob", body)
	})
	if claims[0].Code == http.StatusNoContent {
		claimRequest = []byte(`{"source":"whiteWind","workerId":"w3"}`)
		claims[0], claims[1] = claims[1], claims[0]
	}
	assertStatus(t, claims[0], http.StatusOK)
	assertStatus(t, claims[1], http.StatusNoContent)

	firstBatch := editBatch(t, examples["whiteWind"].Request, func(packet map[string]any) {
		packet["cursor"] = "next-page"
	})
	results := simultaneous(func(_ int) *httptest.ResponseRecorder {
		return server.call("acceptBatch", firstBatch)
	})
	for _, result := range results {
		assertStatus(t, result, http.StatusOK)
		assertBody(t, result, examples["whiteWind"].Response)
	}
	records(t, server, store.ObservationsCollection, 1)
	records(t, server, store.BatchesCollection, 1)

	assertStatus(t, server.call("finishJob", examples["broken"].Request), http.StatusUnprocessableEntity)
	assertStatus(t, server.call("finishJob", examples["finish"].Request), http.StatusUnprocessableEntity)
	if err := server.ResetBootstrapState(); err != nil {
		t.Fatal(err)
	}
	server = openImportServer(t, dir)

	resume := server.call("claimJob", claimRequest)
	assertStatus(t, resume, http.StatusOK)
	assertBody(t, resume, json.RawMessage(`{"runId":"run-1","source":"whiteWind","schemaVersion":1,"cursor":"next-page","sections":["gpu"],"models":[]}`))
	assertStatus(t, server.call("acceptBatch", firstBatch), http.StatusOK)

	secondBatch := editBatch(t, examples["whiteWind"].Request, func(packet map[string]any) {
		packet["batchId"] = "b2"
		accepted := packet["records"].([]any)
		otherSection := make(map[string]any)
		for key, value := range accepted[0].(map[string]any) {
			otherSection[key] = value
		}
		otherSection["category"] = "accessories"
		packet["records"] = append(accepted, otherSection)
	})
	submitSecond := server.call("acceptBatch", secondBatch)
	assertStatus(t, submitSecond, http.StatusOK)
	assertBody(t, submitSecond, json.RawMessage(`{"runId":"run-1","batchId":"b2","accepted":2}`))

	records(t, server, store.BatchesCollection, 2)
	offer := records(t, server, store.OffersCollection, 1)[0]
	seen := map[string]bool{}
	for _, observation := range records(t, server, store.ObservationsCollection, 2) {
		if observation.GetString("offer") != offer.Id {
			t.Fatalf("SKU split across sections: %s", observation.Id)
		}
		var payload struct {
			Category string `json:"category"`
		}
		if err := observation.UnmarshalJSONField("payload", &payload); err != nil {
			t.Fatal(err)
		}
		seen[payload.Category] = true
	}
	if !seen["gpu"] || !seen["accessories"] {
		t.Fatalf("lost section links: %v", seen)
	}

	wrongCount := server.call("finishJob", examples["finish"].Request)
	assertStatus(t, wrongCount, http.StatusUnprocessableEntity)
	finish := bytes.Replace(examples["finish"].Request, []byte(`"count":1`), []byte(`"count":3`), 1)
	assertStatus(t, server.call("finishJob", finish), http.StatusOK)
	assertStatus(t, server.call("acceptBatch", firstBatch), http.StatusOK)
	assertStatus(t, server.call("acceptBatch", examples["duplicate"].Request), http.StatusConflict)
	newBatch := editBatch(t, secondBatch, func(packet map[string]any) {
		packet["batchId"] = "b3"
	})
	assertStatus(t, server.call("acceptBatch", newBatch), http.StatusConflict)
}

func TestImportBatchRollsBackOnWriteFailure(t *testing.T) {
	examples := readExamples(t)
	server := openImportServer(t, t.TempDir())
	enqueueRetail(t, server, "run-1")
	assertStatus(t, server.call("claimJob", examples["claim"].Request), http.StatusOK)

	rejectSecond := true
	server.OnRecordCreate(store.ObservationsCollection).BindFunc(func(event *core.RecordEvent) error {
		if rejectSecond && event.Record.GetInt("position") == 1 {
			return errors.New("synthetic write failure")
		}
		return event.Next()
	})
	batch := editBatch(t, examples["whiteWind"].Request, func(packet map[string]any) {
		records := packet["records"].([]any)
		second := map[string]any{"sku": "G2", "category": "gpu", "title": "Вторая модель", "url": "https://store.example/G2", "fields": []any{}}
		packet["records"] = append(records, second)
		packet["cursor"] = "new-checkpoint"
	})
	assertStatus(t, server.call("acceptBatch", batch), http.StatusInternalServerError)
	for _, collection := range []string{store.BatchesCollection, store.ModelsCollection, store.OffersCollection, store.ObservationsCollection} {
		records(t, server, collection, 0)
	}
	resume := server.call("claimJob", examples["claim"].Request)
	assertStatus(t, resume, http.StatusOK)
	assertBody(t, resume, examples["claim"].Response)

	rejectSecond = false
	retry := server.call("acceptBatch", batch)
	assertStatus(t, retry, http.StatusOK)
	assertBody(t, retry, json.RawMessage(`{"runId":"run-1","batchId":"b1","accepted":2}`))
	records(t, server, store.ObservationsCollection, 2)
}

func TestManufacturerAssignmentRequiresExactModelCoverage(t *testing.T) {
	examples := readExamples(t)
	server := openImportServer(t, t.TempDir())
	previous := savePreviousSnapshot(t, server)
	job := store.JobAssignment{
		RunID: "run-2", Source: store.Manufacturer, SchemaVersion: 1,
		Models: []store.ModelKey{
			{ManufacturerCode: "CODE-G1", Revision: "1.0"},
			{ManufacturerCode: "CODE-G1", Revision: "2.0"},
		},
	}
	if err := store.EnqueueJob(server.PocketBase, job); err != nil {
		t.Fatal(err)
	}
	claim := examples["claim-manufacturer"].Request
	assertStatus(t, server.call("claimJob", claim), http.StatusOK)

	unassignedRevision := editBatch(t, examples["manufacturer"].Request, func(packet map[string]any) {
		packet["cursor"] = "unaccepted"
		valid := packet["records"].([]any)[0]
		wrong := map[string]any{
			"manufacturerCode": "CODE-G1", "revision": "9.9", "status": "unavailable", "fields": []any{},
		}
		packet["records"] = []any{valid, wrong}
	})
	denied := server.call("acceptBatch", unassignedRevision)
	assertStatus(t, denied, http.StatusForbidden)
	assertBody(t, denied, json.RawMessage(`{"requestId":"generated","code":"forbidden","message":"Модель и ревизия не назначены этому запуску","retryable":false}`))
	records(t, server, store.BatchesCollection, 0)
	records(t, server, store.ModelsCollection, 0)
	records(t, server, store.ObservationsCollection, 0)
	firstResume := server.call("claimJob", claim)
	assertStatus(t, firstResume, http.StatusOK)
	assertBody(t, firstResume, json.RawMessage(`{"runId":"run-2","source":"manufacturer","schemaVersion":1,"cursor":null,"sections":[],"models":[{"manufacturerCode":"CODE-G1","revision":"1.0"},{"manufacturerCode":"CODE-G1","revision":"2.0"}]}`))

	firstBatch := editBatch(t, examples["manufacturer"].Request, func(packet map[string]any) {
		packet["cursor"] = "revision-2"
	})
	assertStatus(t, server.call("acceptBatch", firstBatch), http.StatusOK)
	incomplete := server.call("finishJob", []byte(`{"runId":"run-2","source":"manufacturer","schemaVersion":1,"cursor":"revision-2","complete":true,"count":1,"errors":[]}`))
	assertStatus(t, incomplete, http.StatusUnprocessableEntity)
	assertBody(t, incomplete, examples["broken"].Response)
	resume := server.call("claimJob", claim)
	assertStatus(t, resume, http.StatusOK)
	assertBody(t, resume, json.RawMessage(`{"runId":"run-2","source":"manufacturer","schemaVersion":1,"cursor":"revision-2","sections":[],"models":[{"manufacturerCode":"CODE-G1","revision":"1.0"},{"manufacturerCode":"CODE-G1","revision":"2.0"}]}`))

	secondBatch := editBatch(t, examples["manufacturer"].Request, func(packet map[string]any) {
		packet["batchId"] = "b2"
		packet["records"] = []any{map[string]any{
			"manufacturerCode": "CODE-G1", "revision": "2.0", "status": "unavailable", "fields": []any{},
		}}
	})
	assertStatus(t, server.call("acceptBatch", secondBatch), http.StatusOK)
	finish := []byte(`{"runId":"run-2","source":"manufacturer","schemaVersion":1,"cursor":null,"complete":true,"count":2,"errors":[]}`)
	staged := server.call("finishJob", finish)
	assertStatus(t, staged, http.StatusOK)
	assertBody(t, staged, json.RawMessage(`{"runId":"run-2","state":"staged"}`))
	assertStatus(t, server.call("finishJob", finish), http.StatusOK)
	assertStatus(t, server.call("acceptBatch", firstBatch), http.StatusOK)
	statuses := make(map[string]string)
	for _, observation := range records(t, server, store.ObservationsCollection, 2) {
		var payload struct {
			Revision string `json:"revision"`
			Status   string `json:"status"`
		}
		if err := observation.UnmarshalJSONField("payload", &payload); err != nil {
			t.Fatal(err)
		}
		statuses[payload.Revision] = payload.Status
	}
	if statuses["1.0"] != "found" || statuses["2.0"] != "unavailable" {
		t.Fatalf("official outcomes were altered: %v", statuses)
	}
	if publicCatalog(t, server) != previous {
		t.Fatal("manufacturer import changed published catalog")
	}
}

func TestImportMigrationsPreservePreviousCatalog(t *testing.T) {
	server := openImportServer(t, t.TempDir())
	previous := savePreviousSnapshot(t, server)
	const migration = "1797595000_catalog_import.go"
	var target core.MigrationsList
	for _, registered := range core.AppMigrations.Items() {
		if registered.File == migration {
			target.Add(registered)
		}
	}
	runner := core.NewMigrationsRunner(server.PocketBase, target)
	reverted, err := runner.Down(1)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reverted, []string{migration}) {
		t.Fatalf("wrong migrations reverted: %v", reverted)
	}
	if _, err := server.FindCollectionByNameOrId(store.JobsCollection); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("import collection remains after rollback: %v", err)
	}
	if publicCatalog(t, server) != previous {
		t.Fatal("import migration rollback changed published catalog")
	}
	applied, err := runner.Up()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(applied, []string{migration}) {
		t.Fatalf("wrong migrations applied: %v", applied)
	}
	if publicCatalog(t, server) != previous {
		t.Fatal("import migration changed published catalog")
	}
	records(t, server, store.JobsCollection, 0)
}

func editBatch(t *testing.T, raw []byte, edit func(map[string]any)) []byte {
	t.Helper()
	var request struct {
		Packet map[string]any
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&request); err != nil {
		t.Fatal(err)
	}
	edit(request.Packet)
	packet, err := json.Marshal(request.Packet)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := protocol.PacketChecksum(packet)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Appendf(nil, `{"packet":%s,"sha256":%q}`, packet, sum)
}

func simultaneous(run func(int) *httptest.ResponseRecorder) [2]*httptest.ResponseRecorder {
	var responses [2]*httptest.ResponseRecorder
	var wait sync.WaitGroup
	start := make(chan struct{})
	for i := range responses {
		wait.Go(func() {
			<-start
			responses[i] = run(i)
		})
	}
	close(start)
	wait.Wait()
	return responses
}
