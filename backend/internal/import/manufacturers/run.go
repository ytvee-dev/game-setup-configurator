package manufacturers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
)

type Config struct {
	APIURL   string
	Token    string
	WorkerID string
	Manifest Manifest
}

type checkpoint struct {
	Version    int                  `json:"v"`
	Assignment string               `json:"assignment"`
	Next       int                  `json:"next"`
	Cooldowns  map[string]time.Time `json:"cooldowns,omitempty"`
}

// Run processes one assignment returned by the T002 import service.
func Run(ctx context.Context, config Config) (string, error) {
	return run(ctx, config, time.Now, networkDefaults())
}

func run(ctx context.Context, config Config, now func() time.Time, network network) (string, error) {
	models, err := config.Manifest.validate()
	if err != nil {
		return "", err
	}
	base, err := httpURL(config.APIURL)
	if err != nil || !originOnly(base) || base.Scheme != "https" && !loopback(base) {
		return "", errors.New("API URL must be an HTTPS or loopback HTTP origin")
	}
	if !exact(config.WorkerID) || !exact(config.Token) || strings.ContainsAny(config.Token, " \t\r\n") {
		return "", errors.New("worker ID and service token are required")
	}
	api := apiClient{base: base, token: config.Token, network: network}
	job, err := api.claim(ctx, config.WorkerID)
	if err != nil {
		return "", err
	}
	if job == nil {
		return "idle", nil
	}
	assignment, digest, err := assignedModels(*job, models, config.Manifest.Origins)
	if err != nil {
		return "", err
	}
	position, err := resume(*job, digest)
	if err != nil {
		return "", err
	}
	if position.Cooldowns == nil {
		position.Cooldowns = make(map[string]time.Time)
	}
	network.cooldowns = position.Cooldowns
	ref := store.JobRef{RunID: job.RunID, Source: job.Source, SchemaVersion: job.SchemaVersion}
	cursor := job.Cursor
	for position.Next < len(assignment) {
		model := assignment[position.Next]
		entry, issues, err := network.observe(ctx, model, now)
		if err != nil {
			return "", err
		}
		position.Next++
		for host, until := range position.Cooldowns {
			if !until.After(network.now()) {
				delete(position.Cooldowns, host)
			}
		}
		raw, err := json.Marshal(position)
		if err != nil {
			return "", err
		}
		next := string(raw)
		batch := packet{
			JobRef: ref, BatchID: "model-" + strconv.Itoa(position.Next), Cursor: &next, ObservedAt: entry.ObservedAt,
			Records: []record{entry}, Errors: issues,
		}
		if err := api.accept(ctx, batch); err != nil {
			// A lost reply may follow a committed batch. Claim again to obtain
			// the accepted checkpoint before collecting any more documents.
			return "", err
		}
		cursor = &next
	}
	if err := api.finish(ctx, finishReport{JobRef: ref, Cursor: cursor, Complete: true, Count: position.Next, Errors: []issue{}}); err != nil {
		return "", err
	}
	return "staged", nil
}

func assignedModels(job store.JobAssignment, models map[store.ModelKey]ModelSpec, origins map[string][]string) ([]ModelSpec, string, error) {
	if job.Source != store.Manufacturer || job.SchemaVersion != store.SchemaVersion || !exact(job.RunID) ||
		len(job.Models) == 0 || len(job.Sections) != 0 {
		return nil, "", errors.New("unsupported manufacturer job assignment")
	}
	relevantOrigins := map[string][]string{}
	seen := map[store.ModelKey]bool{}
	assignment := make([]ModelSpec, 0, len(job.Models))
	for _, key := range job.Models {
		if seen[key] || !exact(key.ManufacturerCode) || !exact(key.Revision) {
			return nil, "", errors.New("assignment contains an invalid or duplicate model")
		}
		seen[key] = true
		model, ok := models[key]
		if !ok {
			model = ModelSpec{ModelKey: key}
		} else {
			relevantOrigins[model.Brand] = origins[model.Brand]
		}
		assignment = append(assignment, model)
	}
	raw, err := json.Marshal(Manifest{Origins: relevantOrigins, Models: assignment})
	if err != nil {
		return nil, "", err
	}
	digest := sha256.Sum256(raw)
	return assignment, hex.EncodeToString(digest[:]), nil
}

func resume(job store.JobAssignment, digest string) (checkpoint, error) {
	if job.Cursor == nil {
		return checkpoint{Version: 1, Assignment: digest}, nil
	}
	var position checkpoint
	if err := json.Unmarshal([]byte(*job.Cursor), &position); err != nil || position.Version != 1 ||
		position.Assignment != digest || position.Next < 1 || position.Next > len(job.Models) {
		return checkpoint{}, errors.New("job cursor is incompatible with the assigned models or their manifest")
	}
	return position, nil
}

func (network network) observe(ctx context.Context, model ModelSpec, now func() time.Time) (record, []issue, error) {
	if err := ctx.Err(); err != nil {
		return record{}, nil, err
	}
	entry := record{
		ModelKey: model.ModelKey, Brand: model.Brand, Variant: model.Variant,
		ObservedAt: now().UTC().Format(time.RFC3339Nano), Status: found,
		Fields: []field{}, Documents: []document{},
	}
	issues := []issue{}
	if len(model.Sources) == 0 {
		entry.Status = unavailable
		return entry, []issue{{Code: "manifest_missing", ModelKey: model.ModelKey}}, nil
	}
	entry.URL = model.Sources[0].URL
	for i, source := range model.Sources {
		doc, fields := network.collect(ctx, source, model, now().UTC().Format(time.RFC3339Nano))
		if err := ctx.Err(); err != nil {
			return record{}, nil, err
		}
		if i == 0 {
			entry.URL = doc.URL
		}
		if doc.Status == unavailable {
			entry.Status = unavailable
			issues = append(issues, issue{Code: doc.Issue, ModelKey: model.ModelKey, URL: doc.URL, RetryNotBefore: doc.RetryNotBefore})
		}
		entry.add(doc, fields, source.Missing)
	}
	if entry.Status != unavailable && len(entry.verifiedMissing()) > 0 {
		entry.Status = fieldMissing
	}
	if len(entry.Fields) == 0 && entry.Status != unavailable {
		return record{}, nil, fmt.Errorf("no recognized fields for model %q", model.ManufacturerCode)
	}
	return entry, issues, nil
}
