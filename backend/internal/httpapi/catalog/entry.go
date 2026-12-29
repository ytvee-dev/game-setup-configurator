package catalog

import (
	"crypto/rand"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/pocketbase/pocketbase/core"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/query"
)

type entryResponse struct {
	CatalogVersion string       `json:"catalogVersion"`
	ObservedAt     time.Time    `json:"observedAt"`
	Categories     []string     `json:"categories"`
	Cities         []index.City `json:"cities"`
}

type errorResponse struct {
	RequestID      string `json:"requestId"`
	Code           string `json:"code"`
	Message        string `json:"message"`
	Retryable      bool   `json:"retryable"`
	Field          string `json:"field,omitempty"`
	CatalogVersion string `json:"catalogVersion,omitempty"`
}

func Get(event *core.RequestEvent) error {
	snapshot, err := index.ReadPublished(event.App)
	if errors.Is(err, index.ErrNotPublished) {
		return respondError(event, http.StatusServiceUnavailable, "catalog_unavailable", "Каталог ещё не опубликован", true)
	}
	if err != nil {
		event.App.Logger().Error("Read catalog entry", "error", err)
		return respondError(event, http.StatusInternalServerError, "internal_error", "Не удалось прочитать каталог", true)
	}
	params, err := url.ParseQuery(event.Request.URL.RawQuery)
	if err != nil {
		return respondInvalidParam(event, http.StatusBadRequest, "")
	}
	if params.Get("category") != "" {
		return listProducts(event, snapshot, params)
	}
	return event.JSON(http.StatusOK, entryResponse{
		CatalogVersion: snapshot.Version,
		ObservedAt:     snapshot.ObservedAt,
		Categories:     query.Categories(),
		Cities:         snapshot.Cities,
	})
}

func respondError(event *core.RequestEvent, status int, code, message string, retryable bool) error {
	return event.JSON(status, errorResponse{
		RequestID: rand.Text(),
		Code:      code,
		Message:   message,
		Retryable: retryable,
	})
}
