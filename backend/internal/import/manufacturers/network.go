package manufacturers

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gocolly/colly/v2"
)

const (
	maxDocumentSize = 8 << 20
	attempts        = 3
)

var (
	errRedirect       = errors.New("redirect is outside the approved document URLs")
	errResponse       = errors.New("unexpected source response")
	errSourceDeferred = errors.New("manufacturer host requested a delay")
)

type network struct {
	source    *http.Client
	api       *http.Client
	wait      func(context.Context, time.Duration) error
	now       func() time.Time
	cooldowns map[string]time.Time
}

type responseState struct {
	status     int
	retryAfter string
}

func networkDefaults() network {
	return network{
		source: &http.Client{Timeout: 18 * time.Second},
		api: &http.Client{
			Timeout:       18 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		wait:      wait,
		now:       time.Now,
		cooldowns: make(map[string]time.Time),
	}
}

func (network network) retry(ctx context.Context, operation func() (responseState, error)) error {
	for attempt := 1; ; attempt++ {
		response, err := operation()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil || attempt == attempts || !response.retryable(err) {
			return err
		}
		now := network.now()
		notBefore := retryNotBefore(response.retryAfter, now)
		interval := max(time.Duration(attempt)*time.Second, notBefore.Sub(now))
		if interval > time.Minute {
			return errRetryWindow(err, response.status)
		}
		if err := network.wait(ctx, interval); err != nil {
			return err
		}
	}
}

func (response responseState) retryable(err error) bool {
	switch {
	case errors.Is(err, errRedirect), errors.Is(err, errResponse), errors.Is(err, errLayout), errors.Is(err, errIdentity), errors.Is(err, errSourceDeferred):
		return false
	case response.status == 0, response.status == http.StatusOK:
		return true
	default:
		return retryableStatus(response.status)
	}
}

func retryableStatus(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || (status >= 500 && status <= 599)
}

func errRetryWindow(cause error, status int) error {
	return fmt.Errorf("HTTP %d Retry-After exceeds the retry window: %w", status, cause)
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

func (network network) collect(ctx context.Context, source SourceSpec, model ModelSpec, observedAt string) (document, []field) {
	doc := document{RequestedURL: source.URL, URL: source.URL, ObservedAt: observedAt, Coverage: source.Coverage}
	var parse parseHTML
	mimeType := "text/html"
	switch {
	case source.HTML != nil:
		doc.Format = "html"
		parse = func(root *colly.HTMLElement, model ModelSpec) ([]field, *IdentityLabels, error) {
			return readHTML(root, model, *source.HTML)
		}
	case source.SupportTable != nil:
		doc.Format = "supportTable"
		parse = func(root *colly.HTMLElement, model ModelSpec) ([]field, *IdentityLabels, error) {
			return readSupportTable(root, model, *source.SupportTable)
		}
	case source.PDF != nil:
		doc.Format = "pdf"
		doc.IdentityPage = source.PDF.IdentityPage
		mimeType = "application/pdf"
	}
	var fields []field
	err := network.retry(ctx, func() (responseState, error) {
		doc.URL, doc.Identity, doc.RetryNotBefore, fields = source.URL, nil, nil, nil
		return network.fetch(ctx, source, mimeType, &doc, func(response *colly.Response, html *colly.HTMLElement) error {
			var err error
			if parse == nil {
				fields, doc.Identity, err = readPDF(response.Body, model, *source.PDF)
			} else {
				fields, doc.Identity, err = parse(html, model)
			}
			return err
		})
	})
	if err != nil {
		doc.Status, doc.Issue = unavailable, sourceIssue(err)
		if doc.Issue == "source_unavailable" && doc.RetryNotBefore != nil {
			doc.Issue = "source_retry_after"
		}
		return doc, nil
	}
	doc.Status = found
	return doc, fields
}

func (network network) fetch(ctx context.Context, source SourceSpec, mimeType string, doc *document, parse func(*colly.Response, *colly.HTMLElement) error) (responseState, error) {
	client := *network.source
	next := client.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	client.Transport = sourceTransport{network: network, doc: doc, next: next}
	client.CheckRedirect = func(request *http.Request, previous []*http.Request) error {
		if len(previous) >= 5 || !slices.Contains(source.Redirects, request.URL.String()) {
			return errRedirect
		}
		if doc.RetryNotBefore != nil {
			return errSourceDeferred
		}
		return nil
	}
	collector := colly.NewCollector(colly.StdlibContext(ctx), colly.MaxBodySize(maxDocumentSize+1))
	collector.SetClient(&client)
	var response responseState
	var parseErr error
	var parsed bool
	collector.OnRequest(func(request *colly.Request) {
		if request.URL.String() != source.URL {
			parseErr = errRedirect
			request.Abort()
		}
	})
	collector.OnResponseHeaders(func(reply *colly.Response) {
		doc.URL = reply.Request.URL.String()
		response = responseState{status: reply.StatusCode, retryAfter: strings.TrimSpace(reply.Headers.Get("Retry-After"))}
		if reply.StatusCode != http.StatusOK {
			reply.Request.Abort()
			return
		}
		media, _, err := mime.ParseMediaType(reply.Headers.Get("Content-Type"))
		if err != nil || media != mimeType || reply.Headers.Get("Content-Encoding") != "" && reply.Headers.Get("Content-Encoding") != "identity" {
			parseErr = errResponse
			reply.Request.Abort()
		}
	})
	collector.OnResponse(func(reply *colly.Response) {
		if len(reply.Body) > maxDocumentSize {
			parseErr = errResponse
			return
		}
		if mimeType == "application/pdf" {
			parsed, parseErr = true, parse(reply, nil)
		}
	})
	if mimeType == "text/html" {
		collector.OnHTML("html", func(html *colly.HTMLElement) {
			if parseErr == nil {
				parsed, parseErr = true, parse(html.Response, html)
			}
		})
	}
	err := collector.Request(http.MethodGet, source.URL, nil, nil, http.Header{
		"Accept": []string{mimeType}, "Accept-Encoding": []string{"identity"},
	})
	switch {
	case parseErr != nil:
		return response, parseErr
	case response.status != 0 && response.status != http.StatusOK:
		return response, fmt.Errorf("source returned HTTP %d", response.status)
	case err != nil:
		return response, err
	case !parsed:
		return response, errLayout
	default:
		return response, nil
	}
}

type sourceTransport struct {
	network network
	doc     *document
	next    http.RoundTripper
}

// RoundTrip checks every hop and sees intermediate responses before net/http
// consumes them, even when an official redirect has an invalid Location.
func (transport sourceTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	doc := transport.doc
	if transport.network.deferSource(doc, request.URL) {
		return nil, errSourceDeferred
	}
	doc.URL, doc.RetryNotBefore = request.URL.String(), nil
	reply, err := transport.next.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	if retryableStatus(reply.StatusCode) || (reply.StatusCode >= 300 && reply.StatusCode < 400) {
		doc.RetryNotBefore = transport.network.rememberRetryAfter(request.URL, reply.Header.Get("Retry-After"))
	}
	return reply, nil
}

func (network network) rememberRetryAfter(target *url.URL, header string) *time.Time {
	now := network.now()
	host := sourceHost(target)
	until := retryNotBefore(strings.TrimSpace(header), now)
	if until.After(network.cooldowns[host]) {
		network.cooldowns[host] = until
	}
	return network.hostDeadline(host, now)
}

// deferSource is checked before connections to both the manifest URL and every
// approved redirect target. A waiting host does not stall the other documents.
func (network network) deferSource(doc *document, target *url.URL) bool {
	until := network.hostDeadline(sourceHost(target), network.now())
	if until == nil {
		return false
	}
	doc.URL = target.String()
	doc.RetryNotBefore = until
	return true
}

func (network network) hostDeadline(host string, now time.Time) *time.Time {
	until := network.cooldowns[host]
	if !until.After(now) {
		delete(network.cooldowns, host)
		return nil
	}
	return &until
}

func sourceHost(target *url.URL) string {
	return strings.ToLower(strings.TrimSuffix(target.Hostname(), "."))
}

func retryNotBefore(header string, now time.Time) time.Time {
	if header == "" {
		return time.Time{}
	}
	if seconds, err := strconv.ParseUint(header, 10, 64); err == nil || errors.Is(err, strconv.ErrRange) {
		const maxDurationSeconds = uint64((1<<63 - 1) / time.Second)
		if seconds <= maxDurationSeconds {
			return now.Add(time.Duration(seconds) * time.Second).UTC()
		}
		return time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
	}
	date, _ := http.ParseTime(header)
	return date
}

func sourceIssue(err error) string {
	var networkErr net.Error
	switch {
	case errors.Is(err, errSourceDeferred):
		return "source_deferred"
	case errors.Is(err, errRedirect):
		return "redirect_denied"
	case errors.Is(err, errIdentity):
		return "identity_mismatch"
	case errors.Is(err, errLayout), errors.Is(err, errResponse):
		return "document_unrecognized"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &networkErr) && networkErr.Timeout():
		return "source_timeout"
	default:
		return "source_unavailable"
	}
}
