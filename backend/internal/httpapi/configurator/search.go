package configurator

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/pocketbase/pocketbase/core"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/build/service"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/query"
)

const defaultLimit = 15

type searchCursor struct {
	Version  string
	Scope    [sha256.Size]byte
	AfterSKU string
}

func (handler Handler) search(event *core.RequestEvent, result response, input context, needs service.Needs, operation action, snapshot index.Snapshot, products map[string]query.Product) error {
	limit := defaultLimit
	if operation.Limit != nil {
		limit = *operation.Limit
	}
	if limit <= 0 {
		return invalid(event, input.RequestID, "action.limit")
	}
	switch operation.Sort {
	case "", query.PriceAsc, query.PriceDesc:
	default:
		return invalid(event, input.RequestID, "action.sort")
	}
	lines := service.Resolve(input.Lines, products)
	position, err := service.SearchLine(lines, operation.LineID, operation.Category)
	if err != nil {
		return rejected(event, input.RequestID, "action.lineId", err)
	}
	filters, err := searchFilters(operation.Filters)
	if err != nil {
		return invalid(event, input.RequestID, "action.filters")
	}
	criteria := query.Criteria{
		Category: operation.Category, CityID: stringValue(input.CityID), Text: operation.Query,
		Filters: filters, Sort: operation.Sort, Limit: limit,
	}
	scopeData, err := json.Marshal(struct {
		Criteria       query.Criteria
		Session        string
		Revision       int64
		LineID         string
		Needs          service.Needs
		Lines          []service.Line
		CompatibleOnly bool
	}{criteria, input.SessionID, *input.Revision, operation.LineID, needs, input.Lines, operation.CompatibleOnly})
	if err != nil {
		return internalError(event, input.RequestID, err)
	}
	cursor := searchCursor{Version: snapshot.Version, Scope: sha256.Sum256(scopeData)}
	after, err := cursorPosition(stringValue(operation.Cursor), cursor)
	switch {
	case errors.Is(err, query.ErrCatalogChanged):
		return stale(event, input.RequestID, snapshot.Version)
	case err != nil:
		return invalid(event, input.RequestID, "action.cursor")
	}

	// Catalog search loads and sorts the category already. Apply composition
	// checks before slicing it so an excluded candidate doesn't consume a slot.
	criteria.Limit = int(^uint(0) >> 1)
	page, err := query.Search(event.App, snapshot, criteria, "")
	switch {
	case errors.Is(err, query.ErrInvalidCategory):
		return rejected(event, input.RequestID, "action.category", err)
	case err != nil:
		return internalError(event, input.RequestID, err)
	}
	if operation.CompatibleOnly {
		page.Items = slices.DeleteFunc(page.Items, func(product query.Product) bool {
			return !service.Compatible(product, lines, position, needs, handler.Check)
		})
	}
	if after != "" {
		position := slices.IndexFunc(page.Items, func(product query.Product) bool { return product.SKU == after })
		if position < 0 {
			return invalid(event, input.RequestID, "action.cursor")
		}
		page.Items = page.Items[position+1:]
	}
	var nextCursor *string
	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
		cursor.AfterSKU = page.Items[limit-1].SKU
		token, err := json.Marshal(cursor)
		if err != nil {
			return internalError(event, input.RequestID, err)
		}
		next := base64.RawURLEncoding.EncodeToString(token)
		nextCursor = &next
	}

	result.Page = &pageResponse{CatalogVersion: snapshot.Version, ObservedAt: snapshot.ObservedAt,
		Items: page.Items, Filters: page.Filters, NextCursor: nextCursor}
	return event.JSON(http.StatusOK, result)
}

func cursorPosition(token string, expected searchCursor) (string, error) {
	if token == "" {
		return "", nil
	}
	var cursor searchCursor
	data, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || json.Unmarshal(data, &cursor) != nil || cursor.Version == "" || cursor.AfterSKU == "" {
		return "", query.ErrInvalidCursor
	}
	if cursor.Version != expected.Version {
		return "", query.ErrCatalogChanged
	}
	if cursor.Scope != expected.Scope {
		return "", query.ErrInvalidCursor
	}
	return cursor.AfterSKU, nil
}

func searchFilters(raw json.RawMessage) (map[string][]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	invalid := errors.New("expected a filter object with arrays of strings")
	var input map[string][]*string
	if err := json.Unmarshal(raw, &input); err != nil || input == nil {
		return nil, invalid
	}
	filters := make(map[string][]string, len(input))
	for name, values := range input {
		if values == nil {
			return nil, invalid
		}
		filters[name] = make([]string, 0, len(values))
		for _, value := range values {
			if value == nil {
				return nil, invalid
			}
			filters[name] = append(filters[name], *value)
		}
	}
	return filters, nil
}
