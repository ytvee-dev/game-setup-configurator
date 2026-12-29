package manufacturers

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRetryAfterDefersSameHostAcrossDocumentsModelsAndRedirects(t *testing.T) {
	const maker = "https://maker.example.com"
	const mirror = "https://mirror.example.com"
	const waitSeconds = 120 * time.Second
	body := fixture(t, "fit.html")
	var limited, second, destination, other, redirects atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/limited":
			limited.Add(1)
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
		case "/second":
			second.Add(1)
			htmlReply(w, body)
		case "/target":
			destination.Add(1)
			htmlReply(w, body)
		case "/other":
			other.Add(1)
			htmlReply(w, body)
		case "/redirect":
			redirects.Add(1)
			http.Redirect(w, req, maker+"/target", http.StatusFound)
		case "/holding-redirect":
			w.Header().Set("Retry-After", "120")
			http.Redirect(w, req, maker+"/target", http.StatusFound)
		default:
			t.Error("unexpected manufacturer document:", req.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	network := fixtureNetwork(server)
	transport := network.source.Transport.(*http.Transport).Clone()
	transport.DialContext = func(ctx context.Context, transportNetwork, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, transportNetwork, server.Listener.Addr().String())
	}
	t.Cleanup(transport.CloseIdleConnections)
	network.source = &http.Client{Transport: transport}
	now := fixtureDate
	network.now = func() time.Time { return now }
	network.wait = func(context.Context, time.Duration) error {
		t.Error("long Retry-After should not block processing of other documents")
		return nil
	}

	limitedSource := htmlSource(maker+"/limited", ".mode")
	secondSource := htmlSource(maker+"/second", ".mode")
	otherSource := htmlSource(mirror+"/other", ".mode")
	manifest := Manifest{
		Origins: map[string][]string{"Fixture": {maker, mirror}},
		Models:  []ModelSpec{modelSpec(fitIdentity, limitedSource, secondSource, otherSource)},
	}
	if _, err := manifest.validate(); err != nil {
		t.Fatal(err)
	}
	first := observeFixture(t, network, fitIdentity, manifest.Models[0].Sources, now)
	deadline := now.Add(waitSeconds)
	assertDeferredAt(t, first.Documents[0], "source_retry_after", deadline)
	assertDeferredAt(t, first.Documents[1], "source_deferred", deadline)
	if first.Status != unavailable || first.Documents[2].Status != found || len(first.Fields) != 4 ||
		limited.Load() != 1 || second.Load() != 0 || other.Load() != 1 {
		t.Fatalf("same host was contacted again or other host was blocked: %#v", first)
	}

	approvedRedirect := htmlSource(mirror+"/redirect", ".mode")
	approvedRedirect.Redirects = []string{maker + "/target"}
	anotherModel := fitIdentity
	anotherModel.ManufacturerCode = "FIT-002"
	result := observeFixture(t, network, anotherModel, []SourceSpec{secondSource, approvedRedirect}, now)
	assertDeferredAt(t, result.Documents[0], "source_deferred", deadline)
	assertDeferredAt(t, result.Documents[1], "source_deferred", deadline)
	if result.Documents[1].URL != maker+"/target" || second.Load() != 0 || destination.Load() != 0 || redirects.Load() != 1 {
		t.Fatal("the approved redirect contacted its destination during that host's Retry-After")
	}

	now = deadline
	result = observeFixture(t, network, fitIdentity, []SourceSpec{approvedRedirect}, now)
	if result.Status != found || destination.Load() != 1 || result.Documents[0].RetryNotBefore != nil {
		t.Fatalf("redirect did not resume when the destination opened: %#v", result)
	}

	holdingRedirect := htmlSource(mirror+"/holding-redirect", ".mode")
	holdingRedirect.Redirects = []string{maker + "/target"}
	result = observeFixture(t, network, fitIdentity, []SourceSpec{holdingRedirect, otherSource, secondSource}, now)
	assertDeferredAt(t, result.Documents[0], "source_deferred", now.Add(waitSeconds))
	assertDeferredAt(t, result.Documents[1], "source_deferred", now.Add(waitSeconds))
	if result.Documents[0].URL != holdingRedirect.URL || result.Documents[2].Status != found ||
		destination.Load() != 1 || other.Load() != 1 || second.Load() != 1 {
		t.Fatalf("redirect Retry-After applied to the wrong host or was ignored: %#v", result)
	}
}

func TestRetryAfterFromLastAttemptIsKept(t *testing.T) {
	var clock atomic.Int64
	clock.Store(fixtureDate.Unix())
	now := func() time.Time { return time.Unix(clock.Load(), 0).UTC() }
	body := fixture(t, "fit.html")
	var limited, other atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasSuffix(req.URL.Path, "/limited") {
			if limited.Add(1) < attempts {
				w.Header().Set("Retry-After", "2")
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Retry-After", now().Add(7*time.Second).Format(http.TimeFormat))
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		other.Add(1)
		htmlReply(w, body)
	}))
	t.Cleanup(server.Close)
	network := fixtureNetwork(server)
	network.now = now
	var delays []time.Duration
	network.wait = func(_ context.Context, interval time.Duration) error {
		delays = append(delays, interval)
		clock.Add(int64(interval / time.Second))
		return nil
	}

	otherSource := htmlSource(server.URL+"/other", ".mode")
	result := observeFixture(t, network, fitIdentity, []SourceSpec{htmlSource(server.URL+"/limited", ".mode"), otherSource}, fixtureDate)
	deadline := fixtureDate.Add(11 * time.Second)
	assertDeferredAt(t, result.Documents[0], "source_retry_after", deadline)
	assertDeferredAt(t, result.Documents[1], "source_deferred", deadline)
	if limited.Load() != attempts || other.Load() != 0 || !slices.Equal(delays, []time.Duration{2 * time.Second, 2 * time.Second}) {
		t.Fatalf("unexpected retry count or sleep: %d %d %v", limited.Load(), other.Load(), delays)
	}

	clock.Store(deadline.Unix())
	result = observeFixture(t, network, fitIdentity, []SourceSpec{otherSource}, now())
	if result.Status != found || other.Load() != 1 {
		t.Fatalf("short host cooldown did not expire: %#v", result)
	}
}

func assertDeferredAt(t *testing.T, doc document, reason string, deadline time.Time) {
	t.Helper()
	if doc.Status != unavailable || doc.Issue != reason || doc.RetryNotBefore == nil || !doc.RetryNotBefore.Equal(deadline) {
		t.Fatalf("document %s: status=%s issue=%s retryNotBefore=%v; want unavailable %s %s",
			doc.URL, doc.Status, doc.Issue, doc.RetryNotBefore, reason, deadline)
	}
}
