package whitewind

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gocolly/colly/v2"
)

const (
	maxPages = 500
	maxBody  = 8 << 20
)

type retailer struct {
	http   *http.Client
	cities map[string]string
	wait   func(context.Context, time.Duration) error
}

type collectedPage struct {
	lastPage    int
	fingerprint string
	records     []record
	issues      []issue
}

type listing struct {
	Title string `json:"title"`
	Text  string `json:"text"`
	URL   string `json:"url"`
}

type listingEntry struct {
	product
	listing
}

func (manifest Manifest) validate() (map[string]*url.URL, error) {
	if len(manifest.Sections) == 0 || len(manifest.Cities) == 0 {
		return nil, errors.New("the manifest requires section URLs and city mappings")
	}
	for sourceID, cityID := range manifest.Cities {
		id, err := strconv.Atoi(sourceID)
		if err != nil || id <= 0 || strconv.Itoa(id) != sourceID || cityID == "" || strings.TrimSpace(cityID) != cityID {
			return nil, fmt.Errorf("invalid city mapping for retailer location %q", sourceID)
		}
	}
	sections := make(map[string]*url.URL, len(manifest.Sections))
	for id, raw := range manifest.Sections {
		target, err := parseHTTPURL(raw)
		if err != nil || id == "" || strings.TrimSpace(id) != id ||
			!allowedRetailer(target) || !strings.HasPrefix(target.Path, "/offers/") || target.Path == "/offers/" ||
			target.Query().Has("PAGEN_2") {
			return nil, fmt.Errorf("invalid retailer URL for section %q", id)
		}
		sections[id] = target
	}
	return sections, nil
}

func (retailer retailer) collect(ctx context.Context, section string, sectionURL *url.URL, number int, observedAt string) (collectedPage, error) {
	page := collectedPage{records: []record{}, issues: []issue{}}
	target := *sectionURL
	if number > 1 {
		query := target.Query()
		query.Set("PAGEN_2", strconv.Itoa(number))
		target.RawQuery = query.Encode()
	}
	var entries []listingEntry
	var invalid, empty bool
	_, err := retailer.fetch(ctx, &target, func(root *colly.HTMLElement) {
		root.ForEach(".bx_catalog_item", func(_ int, item *colly.HTMLElement) {
			product, err := readProduct(item.Attr("data-product"), true)
			link := item.ChildAttr(".bx_catalog_item_title a", "href")
			card := retailerLink(&target, link, "/offer/")
			title := strings.TrimSpace(item.ChildText(".bx_catalog_item_title a"))
			if err != nil || card == nil || title == "" {
				invalid = true
				return
			}
			entries = append(entries, listingEntry{product, listing{Title: title, Text: strings.TrimSpace(item.Text), URL: card.String()}})
		})
		empty = root.DOM.Find("[data-catalog-empty]").Length() > 0
		root.ForEach("a[href*='PAGEN_2='], a[rel~=next], link[rel~=next]", func(_ int, link *colly.HTMLElement) {
			relNext := slices.Contains(strings.Fields(link.Attr("rel")), "next")
			advertised, valid := paginationPage(&target, link.Attr("href"), number, relNext)
			if !valid {
				invalid = true
				return
			}
			page.lastPage = max(page.lastPage, advertised)
		})
	})
	if err != nil {
		return page, err
	}
	if invalid || len(entries) == 0 && (!empty || number != 1 || page.lastPage > 1) {
		return page, errors.New("unrecognized or incomplete category page")
	}
	seen := make(map[string]listingEntry)
	var skus []string
	for _, entry := range entries {
		if previous, ok := seen[entry.SKU]; ok {
			if previous.product.ID != entry.product.ID || previous.URL != entry.URL {
				return page, errors.New("conflicting listing identities for one SKU")
			}
			continue
		}
		seen[entry.SKU] = entry
		skus = append(skus, entry.SKU)
		data, err := retailer.card(ctx, section, entry, observedAt)
		if err != nil {
			page.issues = append(page.issues, issue{Code: "card_unavailable", Section: section, Page: number, SKU: entry.SKU})
			continue
		}
		data.record.Stocks, err = retailer.stocks(ctx, &target, entry.product.ID, data.stockBlock, data.stockSection)
		if err != nil {
			page.issues = append(page.issues, issue{Code: "stock_unconfirmed", Section: section, Page: number, SKU: entry.SKU})
		}
		page.records = append(page.records, data.record)
	}
	if err := ctx.Err(); err != nil {
		return page, err
	}
	if len(entries) > 0 && len(page.records) == 0 {
		return page, errors.New("no cards on the category page could be read")
	}
	if len(skus) > 0 {
		slices.Sort(skus)
		encoded, err := json.Marshal(skus)
		if err != nil {
			return page, err
		}
		sum := sha256.Sum256(encoded)
		page.fingerprint = hex.EncodeToString(sum[:])
	}
	return page, nil
}

// paginationPage returns zero for links unrelated to this section's pagination.
func paginationPage(base *url.URL, href string, current int, relNext bool) (int, bool) {
	href = strings.TrimSpace(href)
	resolved, err := base.Parse(href)
	if err != nil {
		withoutFragment, _, _ := strings.Cut(href, "#")
		_, rawQuery, _ := strings.Cut(withoutFragment, "?")
		return 0, !relNext && !hasPageParameter(rawQuery)
	}
	query, queryErr := url.ParseQuery(resolved.RawQuery)
	numbers, hasPage := query["PAGEN_2"]
	if !hasPage {
		return 0, !relNext && !hasPageParameter(resolved.RawQuery)
	}
	if queryErr != nil || len(numbers) != 1 {
		return 0, false
	}
	advertised, err := strconv.Atoi(numbers[0])
	if err != nil || advertised < 1 || advertised > maxPages || relNext && advertised != current+1 {
		return 0, false
	}
	if resolved.Path != base.Path || !sameRetailerOrigin(base, resolved) {
		// A broken forward link leaves coverage unknown. Backward links outside
		// the section do not advertise an additional page to collect.
		return 0, !relNext && advertised <= current
	}
	return advertised, true
}

func hasPageParameter(rawQuery string) bool {
	for entry := range strings.SplitSeq(rawQuery, "&") {
		key, _, _ := strings.Cut(entry, "=")
		if key == "PAGEN_2" {
			return true
		}
	}
	return false
}

func (retailer retailer) fetch(ctx context.Context, target *url.URL, parse func(*colly.HTMLElement)) ([]byte, error) {
	for attempt := 1; attempt <= attempts; attempt++ {
		if err := retailer.wait(ctx, 400*time.Millisecond); err != nil {
			return nil, err
		}
		collector := colly.NewCollector(colly.StdlibContext(ctx), colly.AllowedDomains(target.Hostname()))
		collector.Async = false
		collector.CacheDir = ""
		collector.CheckHead = false
		collector.MaxBodySize = maxBody + 1
		collector.ParseHTTPErrorResponse = true
		collector.UserAgent = "GSC White Wind catalog importer"
		collector.SetClient(retailer.http)
		var response *colly.Response
		collector.OnResponse(func(res *colly.Response) { response = res })
		if parse != nil {
			collector.OnHTML("html", func(root *colly.HTMLElement) {
				if response != nil && response.StatusCode == http.StatusOK && len(response.Body) <= maxBody {
					parse(root)
				}
			})
		}
		err := collector.Visit(target.String())
		if err == nil && response != nil {
			if response.StatusCode == http.StatusOK && len(response.Body) <= maxBody {
				return response.Body, nil
			}
			if response.StatusCode == http.StatusOK {
				return nil, errors.New("retailer response exceeds the size limit")
			}
			err = responseError("retailer", response.StatusCode)
			if !retryable(response.StatusCode) {
				return nil, err
			}
		}
		if err == nil {
			err = errors.New("retailer returned no response")
		}
		if ctx.Err() != nil || attempt == attempts {
			return nil, err
		}
		var retryAfter string
		if response != nil {
			retryAfter = response.Headers.Get("Retry-After")
		}
		if err := pauseBeforeRetry(ctx, retailer.wait, retryAfter, attempt); err != nil {
			return nil, err
		}
	}
	return nil, errors.New("retailer attempts exhausted")
}

func parseHTTPURL(raw string) (*url.URL, error) {
	target, err := url.Parse(raw)
	if err != nil || strings.TrimSpace(raw) != raw || target.Hostname() == "" || target.User != nil ||
		target.Fragment != "" || (target.Scheme != "https" && target.Scheme != "http") {
		return nil, errors.New("invalid HTTP URL")
	}
	return target, nil
}

func loopback(target *url.URL) bool {
	ip, err := netip.ParseAddr(target.Hostname())
	return err == nil && ip.IsLoopback()
}

func allowedRetailer(target *url.URL) bool {
	return target.Scheme == "https" && strings.EqualFold(target.Host, "shop.kz") || loopback(target)
}

func retailerLink(base *url.URL, raw, pathPrefix string) *url.URL {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	resolved, err := base.Parse(strings.TrimSpace(raw))
	if err != nil || !sameRetailerOrigin(base, resolved) || !strings.HasPrefix(resolved.Path, pathPrefix) || resolved.Path == pathPrefix && pathPrefix == "/offer/" {
		return nil
	}
	return resolved
}

func sameRetailerOrigin(base, resolved *url.URL) bool {
	return resolved.Scheme == base.Scheme && strings.EqualFold(resolved.Host, base.Host) && resolved.User == nil && resolved.Fragment == ""
}
