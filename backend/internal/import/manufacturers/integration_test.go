package manufacturers

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/app"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/normalize"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
)

func TestCollectorResumesAtCommittedT002Cursor(t *testing.T) {
	const token = "fixture-service-token"
	const runID = "manufacturer-fixture"
	pb := app.New(t.TempDir(), token)
	if err := pb.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pb.ResetBootstrapState() })
	if err := pb.RunAllMigrations(); err != nil {
		t.Fatal(err)
	}
	brokenID := store.ModelIdentity{ModelKey: store.ModelKey{ManufacturerCode: "PDF-UNREADABLE", Revision: "A"}, Brand: "Fixture", Variant: "Retail"}
	models := []store.ModelKey{fitIdentity.ModelKey, memoryIdentity.ModelKey, brokenID.ModelKey}
	if err := store.EnqueueJob(pb, store.JobAssignment{
		RunID: runID, Source: store.Manufacturer, SchemaVersion: store.SchemaVersion, Models: models,
	}); err != nil {
		t.Fatal(err)
	}
	router, err := apis.NewRouter(pb)
	if err != nil {
		t.Fatal(err)
	}
	if err := pb.OnServe().Trigger(&core.ServeEvent{App: pb, Router: router}); err != nil {
		t.Fatal(err)
	}
	handler, err := router.BuildMux()
	if err != nil {
		t.Fatal(err)
	}
	var packetMu sync.Mutex
	var firstPacket []byte
	var acceptRequests int
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/api/internal/acceptBatch" {
			handler.ServeHTTP(w, req)
			return
		}
		packetMu.Lock()
		defer packetMu.Unlock()
		acceptRequests++
		if acceptRequests > attempts {
			handler.ServeHTTP(w, req)
			return
		}
		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if firstPacket == nil {
			firstPacket = body
		} else if !bytes.Equal(body, firstPacket) {
			t.Error("retry did not send the same packet")
		}
		req.Body = io.NopCloser(bytes.NewReader(body))
		receipt := httptest.NewRecorder()
		handler.ServeHTTP(receipt, req)
		if receipt.Code != http.StatusOK {
			t.Errorf("T002 rejected the original packet or its replay: %d %s", receipt.Code, receipt.Body.String())
		}
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(api.Close)

	htmlBody, pdfBody, damaged := fixture(t, "fit.html"), fixture(t, "memory.pdf"), fixture(t, "damaged.pdf")
	var htmlFetches, pdfFetches, damagedFetches, limitedFetches atomic.Int32
	source := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "" {
			t.Error("manufacturer received internal service credentials")
		}
		switch req.URL.Path {
		case "/spec":
			htmlFetches.Add(1)
			htmlReply(w, htmlBody)
		case "/memory.pdf":
			pdfFetches.Add(1)
			w.Header().Set("Content-Type", "application/pdf")
			io.WriteString(w, pdfBody)
		case "/damaged.pdf":
			damagedFetches.Add(1)
			w.Header().Set("Content-Type", "application/pdf")
			io.WriteString(w, damaged)
		case "/limited":
			limitedFetches.Add(1)
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			t.Errorf("unexpected source request %s", req.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(source.Close)

	htmlSpec := htmlSource(source.URL+"/spec", ".mode")
	htmlSpec.Missing = []MissingRule{{
		FieldKey: FieldKey{Name: "height", Condition: "radiator"},
		Section:  "Dimensions / radiator", Label: "Height", Marker: "Not specified",
	}}
	memorySpec := pdfSource(source.URL + "/memory.pdf")
	missingTiming := FieldKey{Name: "memory_timing", Condition: "XMP"}
	memorySpec.Coverage = []FieldKey{missingTiming}
	memorySpec.Missing = []MissingRule{{
		FieldKey: missingTiming, Section: "Performance profiles / XMP", Label: "CAS latency", Omitted: true, KnownLabels: []string{"DDR5 data rate"},
	}}
	config := Config{
		APIURL: api.URL, Token: token, WorkerID: "fixture-manufacturers",
		Manifest: Manifest{
			Origins: map[string][]string{"Fixture": {source.URL}, "Kingston": {source.URL}},
			Models: []ModelSpec{modelSpec(fitIdentity, htmlSpec), modelSpec(memoryIdentity, memorySpec),
				modelSpec(brokenID, pdfSource(source.URL+"/damaged.pdf"), htmlSource(source.URL+"/limited", ".mode"))},
		},
	}
	network := fixtureNetwork(source)
	network.now = func() time.Time { return fixtureDate }
	var delays []time.Duration
	network.wait = func(_ context.Context, delay time.Duration) error {
		delays = append(delays, delay)
		return nil
	}
	now := func() time.Time { return fixtureDate }
	state, err := run(t.Context(), config, now, network)
	if state != "" || err == nil || !strings.Contains(err.Error(), "acceptBatch") || htmlFetches.Load() != 1 ||
		pdfFetches.Load() != 0 || !slices.Equal(delays, []time.Duration{2 * time.Second, 2 * time.Second}) {
		t.Fatalf("lost commit response did not stop at the first confirmed model: state=%q err=%v, html=%d pdf=%d delays=%v",
			state, err, htmlFetches.Load(), pdfFetches.Load(), delays)
	}
	job, err := pb.FindFirstRecordByData(store.JobsCollection, "runId", runID)
	if err != nil {
		t.Fatal(err)
	}
	if job.GetString("state") != "claimed" || job.GetInt("accepted") != 1 || committedCheckpoint(t, job).Next != 1 {
		t.Fatalf("unexpected persisted checkpoint: %s %d %s", job.GetString("state"), job.GetInt("accepted"), job.GetString("cursor"))
	}
	changed := config
	changed.Manifest.Models = slices.Clone(config.Manifest.Models)
	changed.Manifest.Models[1] = modelSpec(memoryIdentity, pdfSource(source.URL+"/other.pdf"))
	if _, err := run(t.Context(), changed, now, network); err == nil || !strings.Contains(err.Error(), "cursor") {
		t.Fatalf("changed source replaced the checked assignment on resume: %v", err)
	}

	next := func() time.Time { return fixtureDate.Add(time.Hour) }
	state, err = run(t.Context(), config, next, network)
	if state != "staged" || err != nil || htmlFetches.Load() != 1 || pdfFetches.Load() != 1 || damagedFetches.Load() != 1 || limitedFetches.Load() != 1 {
		t.Fatalf("resume = %q, %v; source requests: HTML %d, PDF %d, damaged PDF %d, limited %d", state, err,
			htmlFetches.Load(), pdfFetches.Load(), damagedFetches.Load(), limitedFetches.Load())
	}
	if state, err = run(t.Context(), config, next, network); state != "idle" || err != nil {
		t.Fatalf("completed job was served again: %q %v", state, err)
	}
	job, err = pb.FindFirstRecordByData(store.JobsCollection, "runId", runID)
	if err != nil {
		t.Fatal(err)
	}
	position := committedCheckpoint(t, job)
	deadline := fixtureDate.Add(120 * time.Second)
	if job.GetString("state") != "staged" || job.GetInt("accepted") != len(models) || position.Next != len(models) {
		t.Fatalf("unexpected completed state: %s %d %s", job.GetString("state"), job.GetInt("accepted"), job.GetString("cursor"))
	}
	parsed, err := httpURL(source.URL)
	if err != nil {
		t.Fatal(err)
	}
	if !position.Cooldowns[sourceHost(parsed)].Equal(deadline) {
		t.Fatalf("Retry-After was not saved in the T002 cursor: %#v", position)
	}
	receipts, err := pb.FindAllRecords(store.BatchesCollection)
	if err != nil || len(receipts) != len(models) {
		t.Fatalf("packet replay inserted duplicate receipts: %d %v", len(receipts), err)
	}
	limitedBatch, err := pb.FindFirstRecordByData(store.BatchesCollection, "batchId", "model-3")
	if err != nil {
		t.Fatal(err)
	}
	var errorsByDocument []issue
	if err := limitedBatch.UnmarshalJSONField("errors", &errorsByDocument); err != nil {
		t.Fatal(err)
	}
	if len(errorsByDocument) != 2 || errorsByDocument[1].Code != "source_retry_after" ||
		errorsByDocument[1].RetryNotBefore == nil || !errorsByDocument[1].RetryNotBefore.Equal(deadline) {
		t.Fatalf("batch did not retain the retry deadline for the scheduler: %#v", errorsByDocument)
	}
	observations, err := pb.FindAllRecords(store.ObservationsCollection)
	if err != nil || len(observations) != len(models) {
		t.Fatalf("persisted observations = %d, %v", len(observations), err)
	}
	for _, observation := range observations {
		var payload record
		if err := observation.UnmarshalJSONField("payload", &payload); err != nil {
			t.Fatal(err)
		}
		identity, err := pb.FindRecordById(store.ModelsCollection, observation.GetString("model"))
		if err != nil || identity.GetString("manufacturerCode") != payload.ManufacturerCode ||
			identity.GetString("revision") != payload.Revision || identity.GetString("brand") != payload.Brand ||
			identity.GetString("variant") != payload.Variant || identity.GetString("source") != string(store.Manufacturer) {
			t.Fatalf("T002 stored the wrong identity for %s %s: %v", payload.ManufacturerCode, payload.Revision, err)
		}
		switch payload.ModelKey {
		case fitIdentity.ModelKey:
			missing, err := VerifiedMissing(store.Record{Payload: json.RawMessage(observation.GetString("payload"))})
			if err != nil || !slices.Equal(missing, []normalize.FieldKey{heightRadiator}) ||
				payload.Status != fieldMissing || payload.Fields[1].Value != nil || payload.Documents[0].Missing[0].Kind != markerEvidence ||
				textValue(payload.Fields[1].OriginalValue) != "Not specified" || payload.ObservedAt != now().Format(time.RFC3339Nano) {
				t.Fatalf("missing-field proof not recovered from SQLite: %#v %v %v", payload, missing, err)
			}
		case memoryIdentity.ModelKey:
			missing, err := VerifiedMissing(store.Record{Payload: json.RawMessage(observation.GetString("payload"))})
			if err != nil || !slices.Equal(missing, []normalize.FieldKey{{Name: "memory_timing", Condition: "XMP"}}) {
				t.Fatalf("omission proof not recovered from SQLite: %v %v", missing, err)
			}
			if payload.Status != fieldMissing || len(payload.Fields) != 4 || payload.Fields[3].Page != 2 || payload.Fields[3].DocumentRevision != "A" ||
				payload.Fields[3].Source != source.URL+"/memory.pdf" || payload.Fields[3].ObservedAt != next().Format(time.RFC3339Nano) {
				t.Fatalf("PDF observation lost provenance after T002 persistence: %#v", payload)
			}
		case brokenID.ModelKey:
			if payload.Status != unavailable || len(payload.Fields) != 0 || payload.Documents[0].Issue != "document_unrecognized" {
				t.Fatalf("failed PDF should be a distinct attempt at staging: %#v", payload)
			}
			assertDeferredAt(t, payload.Documents[1], "source_retry_after", deadline)
		default:
			t.Fatalf("worker staged an unassigned pair: %#v", payload.ModelKey)
		}
	}
}

func committedCheckpoint(t *testing.T, job *core.Record) checkpoint {
	t.Helper()
	var cursor string
	if err := job.UnmarshalJSONField("cursor", &cursor); err != nil {
		t.Fatal(err)
	}
	var position checkpoint
	if err := json.Unmarshal([]byte(cursor), &position); err != nil {
		t.Fatal(err)
	}
	return position
}
