package catalog

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/pocketbase/pocketbase/core"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/query"
)

const defaultPageLimit = 15

type listResponse struct {
	CatalogVersion string          `json:"catalogVersion"`
	ObservedAt     time.Time       `json:"observedAt"`
	Items          []query.Product `json:"items"`
	Filters        []query.Facet   `json:"filters"`
	NextCursor     *string         `json:"nextCursor"`
}

func listProducts(event *core.RequestEvent, snapshot index.Snapshot, params url.Values) error {
	if version := params.Get("catalogVersion"); version != "" && version != snapshot.Version {
		return respondCatalogChanged(event, snapshot.Version)
	}
	criteria, invalidField := parseCriteria(params)
	if invalidField != "" {
		return respondInvalidParam(event, http.StatusBadRequest, invalidField)
	}
	page, err := query.Search(event.App, snapshot, criteria, params.Get("cursor"))
	switch {
	case errors.Is(err, query.ErrCatalogChanged):
		return respondCatalogChanged(event, snapshot.Version)
	case errors.Is(err, query.ErrInvalidCursor):
		return respondInvalidParam(event, http.StatusBadRequest, "cursor")
	case errors.Is(err, query.ErrInvalidCategory):
		return respondInvalidParam(event, http.StatusUnprocessableEntity, "category")
	case errors.Is(err, query.ErrUnknownCity):
		return respondInvalidParam(event, http.StatusUnprocessableEntity, "cityId")
	case err != nil:
		event.App.Logger().Error("Read catalog products", "error", err)
		return respondError(event, http.StatusInternalServerError, "internal_error", "Не удалось прочитать каталог", true)
	}
	return event.JSON(http.StatusOK, listResponse{
		CatalogVersion: snapshot.Version,
		ObservedAt:     snapshot.ObservedAt,
		Items:          page.Items,
		Filters:        page.Filters,
		NextCursor:     page.NextCursor,
	})
}

func parseCriteria(params url.Values) (query.Criteria, string) {
	criteria := query.Criteria{
		Category: params.Get("category"),
		CityID:   params.Get("cityId"),
		Text:     params.Get("q"),
		Sort:     params.Get("sort"),
		Limit:    defaultPageLimit,
	}
	if params.Has("purchasableOnly") {
		value, err := strconv.ParseBool(params.Get("purchasableOnly"))
		if err != nil {
			return query.Criteria{}, "purchasableOnly"
		}
		criteria.PurchasableOnly = value
	}
	switch criteria.Sort {
	case "", query.PriceAsc, query.PriceDesc:
	default:
		return query.Criteria{}, "sort"
	}
	if params.Has("limit") {
		value := params.Get("limit")
		limit, err := strconv.ParseUint(value, 10, strconv.IntSize-1)
		if err != nil || limit == 0 {
			return query.Criteria{}, "limit"
		}
		criteria.Limit = int(limit)
	}
	if params.Has("filters") {
		criteria.Filters = parseFilters(params.Get("filters"))
		if criteria.Filters == nil {
			return query.Criteria{}, "filters"
		}
	}
	return criteria, ""
}

func parseFilters(raw string) map[string][]string {
	var input map[string][]*string
	if err := json.Unmarshal([]byte(raw), &input); err != nil || input == nil {
		return nil
	}
	filters := make(map[string][]string, len(input))
	for id, values := range input {
		if values == nil {
			return nil
		}
		for _, value := range values {
			if value == nil {
				return nil
			}
			filters[id] = append(filters[id], *value)
		}
	}
	return filters
}

func respondCatalogChanged(event *core.RequestEvent, version string) error {
	return event.JSON(http.StatusConflict, errorResponse{
		RequestID:      rand.Text(),
		Code:           "catalog_changed",
		Message:        "Обновите каталог",
		Retryable:      true,
		CatalogVersion: version,
	})
}

func respondInvalidParam(event *core.RequestEvent, status int, field string) error {
	return event.JSON(status, errorResponse{
		RequestID: rand.Text(),
		Code:      "invalid_request",
		Message:   "Проверьте параметры каталога",
		Field:     field,
	})
}
