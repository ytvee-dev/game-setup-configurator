package whitewind

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
)

// Manifest identifies the retailer URLs and retailer locations for a job.
type Manifest struct {
	Sections map[string]string `json:"sections"`
	Cities   map[string]string `json:"cities"`
}

type Config struct {
	APIURL   string
	Token    string
	WorkerID string
	Manifest Manifest
}

type checkpoint struct {
	Version  int    `json:"v"`
	Manifest string `json:"manifest"`
	Section  int    `json:"section"`
	Page     int    `json:"page"`
	LastPage int    `json:"lastPage"`
	Count    int    `json:"count"`
	Previous string `json:"previous,omitempty"`
}

type issue struct {
	Code    string `json:"code"`
	Section string `json:"section,omitempty"`
	Page    int    `json:"page,omitempty"`
	SKU     string `json:"sku,omitempty"`
}

// Run claims one job and adds observations to its staged import through T002.
func Run(ctx context.Context, config Config) (string, error) {
	return run(ctx, config, time.Now, wait)
}

func run(ctx context.Context, config Config, now func() time.Time, delay func(context.Context, time.Duration) error) (string, error) {
	sections, err := config.Manifest.validate()
	if err != nil {
		return "", err
	}
	base, err := parseHTTPURL(config.APIURL)
	if err != nil || base.Path != "" && base.Path != "/" || base.RawQuery != "" || base.ForceQuery ||
		base.Scheme != "https" && !loopback(base) {
		return "", errors.New("API URL must be an HTTPS or loopback HTTP origin")
	}
	if strings.TrimSpace(config.WorkerID) == "" || strings.TrimSpace(config.Token) == "" ||
		strings.ContainsAny(config.Token, " \t\r\n") {
		return "", errors.New("worker ID and service token are required")
	}
	api := apiClient{base: base, token: config.Token, http: httpClient(), wait: delay}
	job, err := api.claim(ctx, config.WorkerID)
	if err != nil {
		return "", err
	}
	if job == nil {
		return "idle", nil
	}
	if job.Source != store.WhiteWind || job.SchemaVersion != store.SchemaVersion || job.RunID == "" || len(job.Sections) == 0 || len(job.Models) != 0 {
		return "", errors.New("unsupported White Wind job assignment")
	}
	ref := store.JobRef{RunID: job.RunID, Source: job.Source, SchemaVersion: job.SchemaVersion}
	for _, id := range job.Sections {
		if sections[id] == nil {
			return "", fmt.Errorf("job section %q has no URL in the manifest", id)
		}
	}
	manifest, err := json.Marshal(config.Manifest)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(manifest)
	position, err := resume(job, hex.EncodeToString(digest[:]))
	if err != nil {
		return "", err
	}
	scraper := retailer{http: httpClient(), cities: config.Manifest.Cities, wait: delay}
	cursor := job.Cursor
	for position.Section < len(job.Sections) {
		section := job.Sections[position.Section]
		observedAt := now().UTC().Format(time.RFC3339Nano)
		page, err := scraper.collect(ctx, section, sections[section], position.Page, observedAt)
		if err == nil && page.fingerprint != "" && page.fingerprint == position.Previous {
			err = errors.New("pagination repeated the previous page")
		}
		if err != nil {
			return "", incomplete(ctx, api, ref, cursor, position, section, err)
		}

		next := position
		next.Count += len(page.records)
		next.LastPage = max(position.LastPage, page.lastPage, position.Page)
		if next.Page < next.LastPage {
			next.Page++
			next.Previous = page.fingerprint
		} else {
			next.Section++
			next.Page, next.LastPage, next.Previous = 1, 0, ""
		}
		nextCursor, err := json.Marshal(next)
		if err != nil {
			return "", err
		}
		value := string(nextCursor)
		id := strconv.Itoa(position.Section+1) + "-" + strconv.Itoa(position.Page)
		batch := packet{JobRef: ref, BatchID: id, Cursor: &value, ObservedAt: observedAt, Records: page.records, Errors: page.issues}
		if err := api.accept(ctx, batch); err != nil {
			// The server may have committed before a response was lost. A fresh claim
			// reads its checkpoint instead of submitting an older finish report.
			return "", err
		}
		position, cursor = next, &value
	}
	if position.Count == 0 {
		return "", incomplete(ctx, api, ref, cursor, position, "", errors.New("the job returned no offers"))
	}
	if err := api.finish(ctx, finishReport{JobRef: ref, Cursor: cursor, Complete: true, Count: position.Count, Errors: []issue{}}); err != nil {
		return "", err
	}
	return "staged", nil
}

func resume(job *store.JobAssignment, manifest string) (checkpoint, error) {
	position := checkpoint{Version: 1, Manifest: manifest, Page: 1}
	if job.Cursor == nil {
		return position, nil
	}
	position = checkpoint{}
	if err := json.Unmarshal([]byte(*job.Cursor), &position); err != nil || position.Version != 1 ||
		position.Manifest != manifest || position.Section < 0 || position.Section > len(job.Sections) ||
		position.Page < 1 || position.Page > maxPages || position.LastPage > maxPages || position.Count < 0 ||
		(position.Page == 1 && (position.LastPage != 0 || position.Previous != "")) ||
		(position.Page > 1 && (position.Section == len(job.Sections) || position.LastPage < position.Page || position.Previous == "")) {
		return checkpoint{}, errors.New("job cursor is incompatible with this collector or manifest")
	}
	return position, nil
}

func incomplete(ctx context.Context, api apiClient, ref store.JobRef, cursor *string, at checkpoint, section string, cause error) error {
	result := fmt.Errorf("incomplete White Wind import at section %q page %d: %w", section, at.Page, cause)
	if ctx.Err() != nil {
		return result
	}
	report := finishReport{
		JobRef: ref, Cursor: cursor, Count: at.Count,
		Errors: []issue{{Code: "pagination_incomplete", Section: section, Page: at.Page}},
	}
	if err := api.finish(ctx, report); err != nil {
		return errors.Join(result, err)
	}
	return result
}

func httpClient() *http.Client {
	return &http.Client{
		Timeout: 18 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func wait(ctx context.Context, interval time.Duration) error {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
