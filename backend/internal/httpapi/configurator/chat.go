package configurator

import (
	ctx "context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/pocketbase/pocketbase/core"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/build/service"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
)

type chatInput struct {
	Context context
	Message string
	History []chatMessage
}

func Chat(dir string) func(*core.RequestEvent) error {
	p := profile()
	quota := newQuota(dir)
	slots := make(chan struct{}, 6)
	return func(e *core.RequestEvent) error {
		var in chatInput
		r := e.Request
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || !strings.EqualFold(u.Host, r.Host) {
				return e.NoContent(http.StatusForbidden)
			}
		}
		r.Body = http.MaxBytesReader(e.Response, r.Body, 64<<10)
		if err := e.BindBody(&in); err != nil {
			return invalid(e, in.Context.RequestID, "message")
		}
		x := in.Context
		id := x.RequestID
		needs, ok := fullNeeds(x.Needs)
		if !ok || id == "" || len(id) > 128 || x.SessionID == "" || len(x.SessionID) > 128 || x.Revision == nil || *x.Revision < 0 || *x.Revision > 1<<53-2 || x.Lines == nil || len(x.Lines) > 50 || service.ValidateLines(x.Lines) != nil || strings.TrimSpace(in.Message) == "" || len([]rune(in.Message)) > 2000 || len(x.Needs) > 6000 {
			return invalid(e, id, "context")
		}
		unavailable := func() error {
			return failure(e, 503, id, "chat_unavailable", "Консультант временно недоступен. Повторите запрос или откройте конфигуратор.", "", "", true)
		}
		snap, err := index.ReadPublished(e.App)
		if err != nil {
			return unavailable()
		}
		if x.CatalogVersion != nil && *x.CatalogVersion != snap.Version {
			return stale(e, id, snap.Version)
		}
		city := stringValue(x.CityID)
		if x.CityID != nil && !slices.ContainsFunc(snap.Cities, func(i index.City) bool { return i.ID == city }) {
			return invalid(e, id, "cityId")
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			return unavailable()
		}
		products, err := resolveProducts(e.App, snap, city, x.Lines, "")
		if err != nil {
			return unavailable()
		}
		current, err := service.Calculate(service.Build{Revision: *x.Revision, CatalogVersion: snap.Version, CityID: x.CityID, Needs: *needs, Lines: service.Resolve(x.Lines, products)}, service.PilotChecks)
		if err != nil {
			return invalid(e, id, "lines")
		}
		c, err := shortlist(e.App, snap, city, in.Message, products)
		if err != nil {
			return unavailable()
		}
		ip, _, _ := net.SplitHostPort(r.RemoteAddr)
		if os.Getenv("CHAT_BEHIND_CADDY") == "1" {
			if real := net.ParseIP(r.Header.Get("X-Real-IP")); real != nil {
				ip = real.String()
			}
		}
		wait, err := quota.reserve(time.Now(), x.SessionID, ip)
		if err != nil {
			log.Print("chat quota unavailable")
			return unavailable()
		}
		if wait > 0 {
			e.Response.Header().Set("Retry-After", fmt.Sprint(wait))
			return e.JSON(429, map[string]any{"requestId": id, "retryable": true, "retryAfterSeconds": wait, "code": "chat_limit", "message": fmt.Sprintf("Лимит чата исчерпан. Повторите через %d мин.", (wait+59)/60)})
		}
		e.Response.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		e.Response.Header().Set("Cache-Control", "no-store")
		emit := func(kind string, fields map[string]any) error {
			fields["requestId"] = id
			fields["sessionId"] = x.SessionID
			fields["revision"] = *x.Revision
			fields["catalogVersion"] = snap.Version
			fields["type"] = kind
			return json.NewEncoder(e.Response).Encode(fields)
		}
		if err := emit("progress", map[string]any{"text": "Каталог загружен. Учитываю ваш запрос и состав сборки…"}); err != nil {
			return err
		}
		http.NewResponseController(e.Response).Flush()
		responseContext, cancel := ctx.WithTimeout(r.Context(), 55*time.Second)
		defer cancel()
		catalog := chatCatalog{app: e.App, snapshot: snap, city: city, base: current, candidates: c, variants: []variant{}}
		text := p.catalogAnswer(responseContext, in, &catalog)
		latest, err := index.ReadPublished(e.App)
		if err != nil || latest.Version != snap.Version {
			return emit("error", map[string]any{"code": "catalog_changed", "message": "Каталог изменился. Обновите сборку в конфигураторе.", "retryable": true})
		}
		return emit("final", map[string]any{"answerId": rand.Text(), "text": text, "questions": []string{}, "changes": []any{}, "variants": catalog.variants, "build": current})
	}
}

func withSuggestedNeeds(current service.Build, proposal suggestion) service.Build {
	if proposal.BudgetKzt != nil {
		current.Needs.BudgetKzt = proposal.BudgetKzt
	}
	if proposal.Goal != nil && *proposal.Goal != "" {
		goal := cut(*proposal.Goal, 240)
		current.Needs.Goal = &goal
	}
	return current
}
