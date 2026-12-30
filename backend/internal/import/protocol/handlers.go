package protocol

import (
	"crypto/rand"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/pocketbase/pocketbase/core"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
)

func ClaimJob(event *core.RequestEvent) error {
	var request claimRequest
	if _, err := decodeRequest(event, &request); err != nil {
		return invalidRequest(event, err)
	}
	if !request.Source.Valid() || !present(request.WorkerID) {
		return invalidRequest(event, nil)
	}
	job, err := store.ClaimJob(event.App, request.Source, request.WorkerID)
	if err != nil {
		return respondStoreError(event, err)
	}
	if job == nil {
		return event.NoContent(http.StatusNoContent)
	}
	return event.JSON(http.StatusOK, job)
}

func AcceptBatch(event *core.RequestEvent) error {
	return acceptBatch(event, false)
}

func StageRetailerAudit(event *core.RequestEvent) error {
	return acceptBatch(event, true)
}

func acceptBatch(event *core.RequestEvent, audit bool) error {
	var request batchRequest
	if _, err := decodeRequest(event, &request); err != nil {
		return invalidRequest(event, err)
	}
	var prepared packet
	if err := jsonv2.Unmarshal(request.Packet, &prepared, jsonv2.RejectUnknownMembers(true)); err != nil {
		return invalidRequest(event, err)
	}
	computed, err := PacketChecksum(request.Packet)
	if err != nil {
		return invalidRequest(event, err)
	}
	if !strings.EqualFold(computed, request.Checksum) {
		return respondError(event, http.StatusBadRequest, "checksum_mismatch", "Контрольная сумма пакета не совпадает", false)
	}
	batch, err := prepared.batch(computed)
	if err != nil {
		return invalidRequest(event, err)
	}

	var accepted int
	if audit {
		accepted, err = stageRetailerAudit(event.App, prepared, batch)
	} else {
		accepted, err = store.AcceptBatch(event.App, batch)
	}
	if err != nil {
		return respondStoreError(event, err)
	}
	return event.JSON(http.StatusOK, batchResponse{RunID: batch.RunID, BatchID: batch.BatchID, Accepted: accepted})
}

func stageRetailerAudit(app core.App, prepared packet, batch store.Batch) (int, error) {
	incomplete, err := readErrors(batch.Errors)
	if err != nil || incomplete {
		return 0, store.ErrIncomplete
	}
	skus := make(map[string]bool)
	var sections []string
	for i, raw := range prepared.Records {
		var record sourceRecord
		if err := json.Unmarshal(raw, &record); err != nil || skus[batch.Records[i].SKU] {
			return 0, store.ErrJobConflict
		}
		skus[batch.Records[i].SKU] = true
		sections = append(sections, record.Category)
	}
	slices.Sort(sections)
	payload, err := json.Marshal(struct {
		store.JobRef
		Complete bool `json:"complete"`
		Count    int  `json:"count"`
	}{JobRef: batch.JobRef, Complete: true, Count: len(batch.Records)})
	if err != nil {
		return 0, err
	}
	return store.StageRetailerAudit(app, batch, slices.Compact(sections), store.FinishReport{
		JobRef: batch.JobRef, Complete: true, Count: len(batch.Records), Payload: payload,
	})
}

func FinishJob(event *core.RequestEvent) error {
	var request finishRequest
	raw, err := decodeRequest(event, &request)
	if err != nil {
		return invalidRequest(event, err)
	}
	report, err := request.report(raw)
	if err != nil {
		return invalidRequest(event, err)
	}
	if err := store.FinishJob(event.App, report); err != nil {
		return respondStoreError(event, err)
	}
	return event.JSON(http.StatusOK, finishResponse{RunID: report.RunID, State: "staged"})
}

func decodeRequest(event *core.RequestEvent, target any) (json.RawMessage, error) {
	var raw json.RawMessage
	if err := jsonv2.UnmarshalRead(event.Request.Body, &raw); err != nil {
		return nil, err
	}
	return raw, jsonv2.Unmarshal(raw, target, jsonv2.RejectUnknownMembers(true))
}

func invalidRequest(event *core.RequestEvent, err error) error {
	var sizeError *http.MaxBytesError
	if errors.As(err, &sizeError) {
		return respondError(event, http.StatusRequestEntityTooLarge, "request_too_large", "Запрос превышает допустимый размер", false)
	}
	return respondError(event, http.StatusBadRequest, "invalid_request", "Проверьте данные служебного запроса", false)
}

func respondStoreError(event *core.RequestEvent, err error) error {
	switch {
	case errors.Is(err, store.ErrJobNotFound):
		return respondError(event, http.StatusNotFound, "job_not_found", "Запуск импорта не найден", false)
	case errors.Is(err, store.ErrSourceDenied):
		return respondError(event, http.StatusForbidden, "forbidden", "Запуск назначен другому источнику", false)
	case errors.Is(err, store.ErrModelDenied):
		return respondError(event, http.StatusForbidden, "forbidden", "Модель и ревизия не назначены этому запуску", false)
	case errors.Is(err, store.ErrJobConflict):
		return respondError(event, http.StatusConflict, "job_conflict", "Запрос не соответствует состоянию или версии задания", false)
	case errors.Is(err, store.ErrBatchConflict):
		return respondError(event, http.StatusConflict, "batch_conflict", "Пакет с другим содержимым уже принят", false)
	case errors.Is(err, store.ErrIncomplete):
		return respondError(event, http.StatusUnprocessableEntity, "incomplete", "Раздел собран частично", false)
	default:
		event.App.Logger().Error("Catalog import transaction failed", "operation", event.Request.URL.Path)
		return respondError(event, http.StatusInternalServerError, "internal_error", "Не удалось обработать запрос импорта", true)
	}
}

type errorResponse struct {
	RequestID string `json:"requestId"`
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

func respondError(event *core.RequestEvent, status int, code, message string, retryable bool) error {
	return event.JSON(status, errorResponse{
		RequestID: rand.Text(), Code: code, Message: message, Retryable: retryable,
	})
}
