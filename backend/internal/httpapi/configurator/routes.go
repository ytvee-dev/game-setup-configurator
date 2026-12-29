// Package configurator exposes stateless manual build operations.
package configurator

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/pocketbase/pocketbase/core"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/build/actions"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/build/pricing"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/build/service"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/query"
)

type context struct {
	RequestID      string          `json:"requestId"`
	SessionID      string          `json:"sessionId"`
	Revision       *int64          `json:"revision"`
	CatalogVersion *string         `json:"catalogVersion"`
	CityID         *string         `json:"cityId"`
	Needs          json.RawMessage `json:"needs"`
	Lines          []service.Line  `json:"lines"`
}

type action struct {
	Type           string          `json:"type"`
	LineID         string          `json:"lineId"`
	SKU            string          `json:"sku"`
	Quantity       int64           `json:"quantity"`
	Owned          *bool           `json:"owned"`
	CityID         json.RawMessage `json:"cityId"`
	Needs          json.RawMessage `json:"needs"`
	Category       string          `json:"category"`
	Query          string          `json:"q"`
	Filters        json.RawMessage `json:"filters"`
	Sort           string          `json:"sort"`
	Limit          *int            `json:"limit"`
	Cursor         *string         `json:"cursor"`
	CompatibleOnly bool            `json:"compatibleOnly"`
}

type request struct {
	Context context `json:"context"`
	Action  action  `json:"action"`
}

type response struct {
	RequestID      string         `json:"requestId"`
	SessionID      string         `json:"sessionId"`
	Revision       int64          `json:"revision"`
	CatalogVersion string         `json:"catalogVersion"`
	Build          *service.Build `json:"build,omitempty"`
	Page           *pageResponse  `json:"page,omitempty"`
}

type pageResponse struct {
	CatalogVersion string          `json:"catalogVersion"`
	ObservedAt     time.Time       `json:"observedAt"`
	Items          []query.Product `json:"items"`
	Filters        []query.Facet   `json:"filters"`
	NextCursor     *string         `json:"nextCursor"`
}

type errorResponse struct {
	RequestID      string `json:"requestId"`
	Code           string `json:"code"`
	Message        string `json:"message"`
	Retryable      bool   `json:"retryable"`
	Field          string `json:"field,omitempty"`
	CatalogVersion string `json:"catalogVersion,omitempty"`
}

type Handler struct {
	Check service.Checker
}

func (handler Handler) Configure(event *core.RequestEvent) error {
	var payload request
	if err := event.BindBody(&payload); err != nil {
		return invalid(event, payload.Context.RequestID, "")
	}
	return handler.run(event, payload.Context, payload.Action, false)
}

func (handler Handler) Preview(event *core.RequestEvent) error {
	var input context
	if err := event.BindBody(&input); err != nil {
		return invalid(event, input.RequestID, "")
	}
	return handler.run(event, input, action{Type: "inspect"}, true)
}

func (handler Handler) run(event *core.RequestEvent, input context, operation action, preview bool) error {
	if strings.TrimSpace(input.RequestID) == "" || strings.TrimSpace(input.SessionID) == "" ||
		input.Revision == nil || *input.Revision < 0 || *input.Revision > 1<<53-1 || input.Needs == nil || input.Lines == nil {
		return invalid(event, input.RequestID, "")
	}
	if err := service.ValidateLines(input.Lines); err != nil {
		return rejected(event, input.RequestID, "lines", err)
	}
	needs, ok := fullNeeds(input.Needs)
	if !ok {
		field := "context.needs"
		if preview {
			field = "needs"
		}
		return invalid(event, input.RequestID, field)
	}
	if err := prepare(&input, needs, operation); err != nil {
		return invalid(event, input.RequestID, err.Error())
	}
	snapshot, err := index.ReadPublished(event.App)
	switch {
	case errors.Is(err, index.ErrNotPublished):
		return failure(event, http.StatusServiceUnavailable, input.RequestID, "catalog_unavailable", "Каталог ещё не опубликован", "", "", true)
	case err != nil:
		return internalError(event, input.RequestID, err)
	}
	initialRead := (operation.Type == "inspect" || operation.Type == "search") &&
		*input.Revision == 0 && len(input.Lines) == 0
	if input.CatalogVersion == nil && !preview && !initialRead {
		return stale(event, input.RequestID, snapshot.Version)
	}
	if input.CatalogVersion != nil && *input.CatalogVersion != snapshot.Version {
		return stale(event, input.RequestID, snapshot.Version)
	}
	cityID := stringValue(input.CityID)
	if input.CityID != nil && !slices.ContainsFunc(snapshot.Cities, func(city index.City) bool { return city.ID == cityID }) {
		field := "cityId"
		if operation.Type == "setCity" {
			field = "action.cityId"
		}
		return rejected(event, input.RequestID, field, query.ErrUnknownCity)
	}

	products, err := resolveProducts(event.App, snapshot, cityID, input.Lines, operation.SKU)
	if err != nil {
		return internalError(event, input.RequestID, err)
	}
	result := response{RequestID: input.RequestID, SessionID: input.SessionID,
		Revision: *input.Revision, CatalogVersion: snapshot.Version}
	if operation.Type == "search" {
		return handler.search(event, result, input, *needs, operation, snapshot, products)
	}

	lines := input.Lines
	switch operation.Type {
	case "inspect", "setCity", "setNeeds":
	case "setOwned":
		lines, err = service.SetOwned(lines, operation.LineID, *operation.Owned, products)
	case "add", "replace", "setQuantity", "remove":
		lines, err = service.Edit(lines, actions.Action{Kind: actions.Kind(operation.Type),
			LineID: operation.LineID, SKU: operation.SKU, Quantity: operation.Quantity,
			Owned: operation.Owned != nil && *operation.Owned}, products, rand.Text)
	default:
		return invalid(event, input.RequestID, "action.type")
	}
	if err != nil {
		return rejected(event, input.RequestID, actionField(operation.Type, err), err)
	}
	build, err := service.Calculate(service.Build{Revision: result.Revision, CatalogVersion: snapshot.Version,
		CityID: input.CityID, Needs: *needs, Lines: service.Resolve(lines, products)}, handler.Check)
	if err != nil {
		return rejected(event, input.RequestID, "needs.budgetKzt", err)
	}
	result.Build = &build
	return event.JSON(http.StatusOK, result)
}

func prepare(input *context, needs *service.Needs, operation action) error {
	switch operation.Type {
	case "inspect", "search", "remove", "replace", "setQuantity":
	case "add", "setOwned":
		if operation.Owned == nil {
			return errors.New("action.owned")
		}
	case "setCity":
		if len(operation.CityID) == 0 || json.Unmarshal(operation.CityID, &input.CityID) != nil {
			return errors.New("action.cityId")
		}
	case "setNeeds":
		replacement, ok := fullNeeds(operation.Needs)
		if !ok {
			return errors.New("action.needs")
		}
		*needs = *replacement
	default:
		return errors.New("action.type")
	}
	return nil
}

func fullNeeds(raw json.RawMessage) (*service.Needs, bool) {
	var fields map[string]json.RawMessage
	var needs service.Needs
	if json.Unmarshal(raw, &fields) != nil || json.Unmarshal(raw, &needs) != nil {
		return nil, false
	}
	for _, name := range []string{"goal", "budgetKzt", "games", "resolution", "targetFps", "wifi", "usb", "peripherals", "notes"} {
		if _, ok := fields[name]; !ok {
			return nil, false
		}
	}
	if string(fields["wifi"]) != "null" {
		var wifi map[string]json.RawMessage
		if json.Unmarshal(fields["wifi"], &wifi) != nil ||
			len(wifi["minimum"]) == 0 || !hasNonNullFields(wifi, "integratedOnly") {
			return nil, false
		}
	}
	var usb []map[string]json.RawMessage
	if json.Unmarshal(fields["usb"], &usb) != nil || usb == nil {
		return nil, false
	}
	for _, port := range usb {
		if !hasNonNullFields(port, "connector", "minimumMbps", "location", "count", "free") {
			return nil, false
		}
	}
	if !nonNullStrings(fields["games"]) || !nonNullStrings(fields["peripherals"]) {
		return nil, false
	}
	return &needs, true
}

func hasNonNullFields(fields map[string]json.RawMessage, names ...string) bool {
	for _, name := range names {
		value := fields[name]
		if len(value) == 0 || string(value) == "null" {
			return false
		}
	}
	return true
}

func nonNullStrings(raw json.RawMessage) bool {
	var entries []*string
	return json.Unmarshal(raw, &entries) == nil && entries != nil &&
		!slices.Contains(entries, nil)
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func resolveProducts(app core.App, snapshot index.Snapshot, city string, lines []service.Line, selectedSKU string) (map[string]query.Product, error) {
	wanted := make(map[string]bool, len(lines)+1)
	for _, line := range lines {
		wanted[line.SKU] = true
	}
	if selectedSKU != "" {
		wanted[selectedSKU] = true
	}
	products := make(map[string]query.Product, len(wanted))
	for _, category := range query.Categories() {
		if len(products) == len(wanted) {
			break
		}
		page, err := query.Search(app, snapshot, query.Criteria{
			Category: category, CityID: city, Limit: int(^uint(0) >> 1),
		}, "")
		if err != nil {
			return nil, err
		}
		for _, product := range page.Items {
			if wanted[product.SKU] {
				products[product.SKU] = product
			}
		}
	}
	return products, nil
}

func actionField(kind string, err error) string {
	switch {
	case errors.Is(err, actions.ErrLineNotFound):
		return "action.lineId"
	case errors.Is(err, actions.ErrInvalidQuantity), kind == "setQuantity":
		return "action.quantity"
	case kind == "setOwned":
		return "action.owned"
	default:
		return "action.sku"
	}
}

func rejected(event *core.RequestEvent, id, field string, err error) error {
	code, message := "invalid_action", "Проверьте выбранное действие и состав"
	switch {
	case errors.Is(err, actions.ErrStarterIncomplete):
		code, message = "starter_incomplete", "Сначала выберите видеокарту, память и процессор"
	case errors.Is(err, pricing.ErrNotAvailable), errors.Is(err, actions.ErrNotAvailable):
		code, message = "not_available", "Наличие для покупки не подтверждено"
	case errors.Is(err, pricing.ErrCannotMarkOwned), errors.Is(err, actions.ErrCannotMarkOwned):
		code, message = "cannot_mark_owned", "Модель недоступна для выбора как собственная"
	case errors.Is(err, actions.ErrUnknownSKU):
		code, message = "unknown_sku", "Модель отсутствует в текущем срезе"
	}
	return failure(event, http.StatusUnprocessableEntity, id, code, message, field, "", false)
}

func invalid(event *core.RequestEvent, id, field string) error {
	return failure(event, http.StatusBadRequest, id, "invalid_request", "Проверьте параметры запроса", field, "", false)
}

func stale(event *core.RequestEvent, id, version string) error {
	return failure(event, http.StatusConflict, id, "catalog_changed", "Повторите проверку с новой версией", "", version, true)
}

func internalError(event *core.RequestEvent, id string, err error) error {
	event.App.Logger().Error("Read published catalog for configurator", "error", err)
	return failure(event, http.StatusInternalServerError, id, "internal_error", "Не удалось прочитать каталог", "", "", true)
}

func failure(event *core.RequestEvent, status int, id, code, message, field, version string, retryable bool) error {
	if id == "" {
		id = rand.Text()
	}
	return event.JSON(status, errorResponse{RequestID: id, Code: code, Message: message,
		Field: field, CatalogVersion: version, Retryable: retryable})
}
