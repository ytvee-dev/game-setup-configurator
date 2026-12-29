package manufacturers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/import/protocol"
)

type packet struct {
	store.JobRef
	Cursor     *string  `json:"cursor"`
	BatchID    string   `json:"batchId"`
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
	base    *url.URL
	token   string
	network network
}

func (api apiClient) claim(ctx context.Context, worker string) (*store.JobAssignment, error) {
	input := struct {
		Source   store.Source `json:"source"`
		WorkerID string       `json:"workerId"`
	}{store.Manufacturer, worker}
	var job store.JobAssignment
	status, err := api.post(ctx, "claimJob", input, &job)
	if err != nil || status == http.StatusNoContent {
		return nil, err
	}
	return &job, nil
}

func (api apiClient) accept(ctx context.Context, batch packet) error {
	raw, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	checksum, err := protocol.PacketChecksum(raw)
	if err != nil {
		return err
	}
	input := struct {
		Packet json.RawMessage `json:"packet"`
		SHA256 string          `json:"sha256"`
	}{raw, checksum}
	var receipt struct {
		RunID    string `json:"runId"`
		BatchID  string `json:"batchId"`
		Accepted int    `json:"accepted"`
	}
	if _, err := api.post(ctx, "acceptBatch", input, &receipt); err != nil {
		return err
	}
	if receipt.RunID != batch.RunID || receipt.BatchID != batch.BatchID || receipt.Accepted != len(batch.Records) {
		return errors.New("acceptBatch returned an unexpected receipt")
	}
	return nil
}

func (api apiClient) finish(ctx context.Context, report finishReport) error {
	var result struct {
		RunID string `json:"runId"`
		State string `json:"state"`
	}
	if _, err := api.post(ctx, "finishJob", report, &result); err != nil {
		return err
	}
	if result.RunID != report.RunID || result.State != "staged" {
		return errors.New("finishJob returned an unexpected state")
	}
	return nil
}

func (api apiClient) post(ctx context.Context, operation string, input, result any) (int, error) {
	// Every transport retry uses the same bytes, including observations and timestamps.
	body, err := json.Marshal(input)
	if err != nil {
		return 0, err
	}
	target := api.base.JoinPath("api", "internal", operation)
	var status int
	err = api.network.retry(ctx, func() (responseState, error) {
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(body))
		if err != nil {
			return responseState{}, err
		}
		request.Header.Set("Authorization", "Bearer "+api.token)
		request.Header.Set("Content-Type", "application/json")
		reply, err := api.network.api.Do(request)
		if err != nil {
			return responseState{}, err
		}
		defer reply.Body.Close()
		status = reply.StatusCode
		response := responseState{status: status, retryAfter: strings.TrimSpace(reply.Header.Get("Retry-After"))}
		switch {
		case status == http.StatusNoContent && operation == "claimJob":
			return response, nil
		case status != http.StatusOK:
			return response, fmt.Errorf("HTTP %d", status)
		}
		const maxResponse = 2 << 20
		raw, err := io.ReadAll(io.LimitReader(reply.Body, maxResponse+1))
		if err != nil {
			return response, err
		}
		if len(raw) > maxResponse {
			return response, errResponse
		}
		if err := json.Unmarshal(raw, result); err != nil {
			var syntax *json.SyntaxError
			if errors.As(err, &syntax) {
				return response, errors.New("invalid API response")
			}
			return response, errResponse
		}
		return response, nil
	})
	if err != nil {
		return status, fmt.Errorf("%s: %w", operation, err)
	}
	return status, nil
}
