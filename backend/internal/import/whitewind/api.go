package whitewind

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/import/protocol"
)

const attempts = 3

type packet struct {
	store.JobRef
	BatchID    string   `json:"batchId"`
	Cursor     *string  `json:"cursor"`
	ObservedAt string   `json:"observedAt"`
	Records    []record `json:"records"`
	Errors     []issue  `json:"errors"`
}

type finishReport struct {
	store.JobRef
	Cursor   *string `json:"cursor"`
	Complete bool    `json:"complete"`
	Count    int     `json:"count"`
	Errors   []issue `json:"errors"`
}

type apiClient struct {
	base  *url.URL
	token string
	http  *http.Client
	wait  func(context.Context, time.Duration) error
}

func (api apiClient) claim(ctx context.Context, workerID string) (*store.JobAssignment, error) {
	var job store.JobAssignment
	target := struct {
		Source   store.Source `json:"source"`
		WorkerID string       `json:"workerId"`
	}{store.WhiteWind, workerID}
	status, err := api.post(ctx, "claimJob", target, &job)
	if status == http.StatusNoContent || err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, responseError("claimJob", status)
	}
	return &job, nil
}

func (api apiClient) accept(ctx context.Context, batch packet) error {
	raw, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	digest, err := protocol.PacketChecksum(raw)
	if err != nil {
		return err
	}
	target := struct {
		Packet json.RawMessage `json:"packet"`
		SHA256 string          `json:"sha256"`
	}{raw, digest}
	var receipt struct {
		RunID    string `json:"runId"`
		BatchID  string `json:"batchId"`
		Accepted *int   `json:"accepted"`
	}
	status, err := api.post(ctx, "acceptBatch", target, &receipt)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return responseError("acceptBatch", status)
	}
	if receipt.RunID != batch.RunID || receipt.BatchID != batch.BatchID || receipt.Accepted == nil || *receipt.Accepted != len(batch.Records) {
		return errors.New("acceptBatch returned an unexpected receipt")
	}
	return nil
}

func (api apiClient) finish(ctx context.Context, report finishReport) error {
	var finished struct {
		RunID string `json:"runId"`
		State string `json:"state"`
	}
	status, err := api.post(ctx, "finishJob", report, &finished)
	if err != nil {
		return err
	}
	if !report.Complete && status == http.StatusUnprocessableEntity {
		return nil
	}
	if status != http.StatusOK {
		return responseError("finishJob", status)
	}
	if !report.Complete || finished.RunID != report.RunID || finished.State != "staged" {
		return errors.New("finishJob returned an unexpected result")
	}
	return nil
}

func (api apiClient) post(ctx context.Context, operation string, payload, result any) (int, error) {
	// Encode once. Retrying acceptBatch must replay precisely the same packet.
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	target := api.base.JoinPath("api", "internal", operation)
	for attempt := 1; attempt <= attempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(body))
		if err != nil {
			return 0, err
		}
		req.Header.Set("Authorization", "Bearer "+api.token)
		req.Header.Set("Content-Type", "application/json")
		res, err := api.http.Do(req)
		if err != nil {
			if ctx.Err() != nil || attempt == attempts {
				return 0, fmt.Errorf("%s: %w", operation, err)
			}
			if err := api.wait(ctx, time.Duration(attempt)*time.Second); err != nil {
				return 0, err
			}
			continue
		}
		var readErr error
		if res.StatusCode == http.StatusOK {
			var raw []byte
			raw, readErr = io.ReadAll(io.LimitReader(res.Body, 64<<10+1))
			if readErr == nil && len(raw) > 64<<10 {
				readErr = errors.New("API response exceeds the size limit")
			}
			if readErr == nil {
				readErr = json.Unmarshal(raw, result)
			}
		}
		_ = res.Body.Close()
		if readErr == nil && !retryable(res.StatusCode) {
			return res.StatusCode, nil
		}
		if attempt == attempts {
			if readErr != nil {
				return res.StatusCode, fmt.Errorf("%s response: %w", operation, readErr)
			}
			return res.StatusCode, responseError(operation, res.StatusCode)
		}
		if err := pauseBeforeRetry(ctx, api.wait, res.Header.Get("Retry-After"), attempt); err != nil {
			return res.StatusCode, fmt.Errorf("%s: %w", operation, err)
		}
	}
	return 0, errors.New("API attempts exhausted")
}

func responseError(operation string, status int) error {
	return fmt.Errorf("%s returned HTTP %d", operation, status)
}

func retryable(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500 && status <= 599
}

func pauseBeforeRetry(ctx context.Context, delay func(context.Context, time.Duration) error, header string, attempt int) error {
	interval := time.Duration(attempt) * time.Second
	header = strings.TrimSpace(header)
	if seconds, err := strconv.Atoi(header); err == nil && seconds >= 0 {
		if seconds > 60 {
			return errors.New("Retry-After exceeds the retry window")
		}
		interval = max(interval, time.Duration(seconds)*time.Second)
	} else if date, err := http.ParseTime(header); err == nil {
		interval = max(interval, time.Until(date))
	}
	if interval > time.Minute {
		return errors.New("Retry-After exceeds the retry window")
	}
	return delay(ctx, interval)
}
