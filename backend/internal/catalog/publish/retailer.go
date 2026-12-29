package publish

import (
	"bytes"
	"cmp"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pocketbase/pocketbase/core"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/normalize"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/query"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
)

// Policy carries an isolated synthetic admission profile while Q-06 is open.
type Policy struct {
	Admission string              `json:"admission"`
	Sections  map[string]string   `json:"sections"`
	Cities    []index.City        `json:"cities"`
	Profiles  []normalize.Profile `json:"profiles"`
}

const SyntheticAdmission = "synthetic"

func (policy Policy) Validate() error {
	if policy.Admission != SyntheticAdmission || len(policy.Sections) == 0 || len(policy.Cities) == 0 || len(policy.Profiles) == 0 {
		return errors.New("catalog requires explicit synthetic admission, sections, cities and profiles while Q-06 is open")
	}
	cities := make(map[string]bool)
	for _, city := range policy.Cities {
		if !exact(city.ID) || !exact(city.Name) || cities[city.ID] {
			return errors.New("catalog city directory has an invalid or duplicate city")
		}
		cities[city.ID] = true
	}
	profiles := make(map[string]bool)
	for _, profile := range policy.Profiles {
		if !query.ValidCategory(profile.Category) || profiles[profile.Category] || len(profile.AllowedBrands) == 0 {
			return fmt.Errorf("invalid or duplicate admission profile %q", profile.Category)
		}
		profiles[profile.Category] = true
		brands := make(map[string]bool)
		for _, brand := range profile.AllowedBrands {
			if !exact(brand) || brands[brand] {
				return fmt.Errorf("invalid or duplicate brand in profile %q", profile.Category)
			}
			brands[brand] = true
		}
		fields := make(map[normalize.FieldKey]bool)
		hasOfficialRequirement := false
		for _, field := range profile.Fields {
			if !exact(field.Key.Name) || strings.EqualFold(field.Key.Name, "color") || fields[field.Key] ||
				!validSelector(field.Manufacturer) || !validSelector(field.WhiteWind) {
				return fmt.Errorf("invalid field in profile %q", profile.Category)
			}
			fields[field.Key] = true
			hasOfficialRequirement = hasOfficialRequirement || field.Required && field.Manufacturer != nil
		}
		if !hasOfficialRequirement {
			return fmt.Errorf("profile %q must require at least one verified manufacturer parameter", profile.Category)
		}
	}
	for section, category := range policy.Sections {
		if !exact(section) || !profiles[category] {
			return fmt.Errorf("section %q requires an admission profile", section)
		}
	}
	return nil
}

func validSelector(selector *normalize.Selector) bool {
	return selector == nil || exact(selector.Name) && strings.TrimSpace(selector.Section) == selector.Section
}

func exact(value string) bool {
	return value != "" && strings.TrimSpace(value) == value
}

func (policy Policy) SectionIDs() []string {
	sections := make([]string, 0, len(policy.Sections))
	for section := range policy.Sections {
		sections = append(sections, section)
	}
	slices.Sort(sections)
	return sections
}

type RetailerSnapshot struct {
	RunID      string
	ObservedAt time.Time
	Offers     []Offer
}

type Offer struct {
	SKU          string
	Observation  Observation
	Observations []string
	Sections     []string
	Exclusion    string
	Projection   query.Projection
}

func (offer Offer) Model() store.ModelIdentity {
	return offer.Observation.Record.Model
}

type retailerCheckpoint struct {
	Version  int    `json:"v"`
	Manifest string `json:"manifest"`
	Section  int    `json:"section"`
	Page     int    `json:"page"`
	LastPage int    `json:"lastPage"`
	Count    int    `json:"count"`
	Previous string `json:"previous"`
}

type retailerPage struct {
	sequence int
	section  string
	batchID  string
	accepted int
	issues   []SourceIssue
}

func checkRetailerPages(app core.App, job *core.Record, sections []string) (map[string]retailerPage, time.Time, error) {
	cursor, err := CheckFinish(job, store.WhiteWind)
	if err != nil {
		return nil, time.Time{}, err
	}
	var assigned []string
	if err := job.UnmarshalJSONField("sections", &assigned); err != nil {
		return nil, time.Time{}, err
	}
	if !slices.Equal(assigned, sections) {
		return nil, time.Time{}, errors.New("retailer assignment does not cover the configured sections")
	}
	receipts, err := Receipts(app, job.Id)
	if err != nil {
		return nil, time.Time{}, err
	}
	byID := make(map[string]*core.Record, len(receipts))
	for _, receipt := range receipts {
		byID[receipt.GetString("batchId")] = receipt
	}
	pages := make(map[string]retailerPage, len(receipts))
	position := retailerCheckpoint{Page: 1}
	var latest time.Time
	lastCursor := ""
	for position.Section < len(sections) {
		section := sections[position.Section]
		id := strconv.Itoa(position.Section+1) + "-" + strconv.Itoa(position.Page)
		batch, exists := byID[id]
		if !exists {
			return nil, time.Time{}, fmt.Errorf("missing retailer receipt %q for section %q", id, section)
		}
		var checkpoint *string
		if err := batch.UnmarshalJSONField("cursor", &checkpoint); err != nil {
			return nil, time.Time{}, err
		}
		accepted := batch.GetInt("accepted")
		if checkpoint == nil || accepted < 0 {
			return nil, time.Time{}, errors.New("invalid retailer receipt")
		}
		next, err := nextRetailerPosition(position, *checkpoint, accepted, len(sections))
		if err != nil {
			return nil, time.Time{}, fmt.Errorf("retailer receipt %q: %w", id, err)
		}
		at, err := time.Parse(time.RFC3339Nano, batch.GetString("observedAt"))
		if err != nil {
			return nil, time.Time{}, err
		}
		if at.After(latest) {
			latest = at.UTC()
		}
		var issues []SourceIssue
		if err := batch.UnmarshalJSONField("errors", &issues); err != nil {
			return nil, time.Time{}, err
		}
		for _, issue := range issues {
			if !exact(issue.SKU) || issue.Section != section || issue.Page != position.Page ||
				(issue.Code != "card_unavailable" && issue.Code != "stock_unconfirmed") {
				return nil, time.Time{}, fmt.Errorf("invalid or incomplete retailer page %q", id)
			}
		}
		if accepted == 0 && (position.Page != 1 || next.Section == position.Section || len(issues) != 0) {
			return nil, time.Time{}, fmt.Errorf("empty retailer page %q does not prove an empty section", id)
		}
		pages[batch.Id] = retailerPage{sequence: len(pages), section: section, batchID: id, accepted: accepted, issues: issues}
		position, lastCursor = next, *checkpoint
	}
	if lastCursor != *cursor || len(pages) != len(receipts) || position.Count != job.GetInt("accepted") {
		return nil, time.Time{}, errors.New("retailer receipts do not match the finish report")
	}
	return pages, latest, nil
}

func nextRetailerPosition(current retailerCheckpoint, raw string, accepted, sections int) (retailerCheckpoint, error) {
	var next retailerCheckpoint
	if err := json.Unmarshal([]byte(raw), &next); err != nil {
		return next, err
	}
	if next.Version != 1 || !validDigest(next.Manifest) || (current.Manifest != "" && next.Manifest != current.Manifest) ||
		next.Count != current.Count+accepted || next.Section > sections {
		return next, errors.New("inconsistent retailer checkpoint")
	}
	if next.Section == current.Section && next.Page == current.Page+1 &&
		next.LastPage >= next.Page && next.LastPage >= current.LastPage && next.LastPage <= 500 &&
		validDigest(next.Previous) && next.Previous != current.Previous {
		return next, nil
	}
	if next.Section == current.Section+1 && next.Page == 1 && next.LastPage == 0 &&
		next.Previous == "" && current.Page >= current.LastPage {
		return next, nil
	}
	return next, errors.New("retailer checkpoint skips a page or section")
}

func validDigest(raw string) bool {
	decoded, err := hex.DecodeString(raw)
	return err == nil && len(decoded) == 32
}

func ReadRetailer(app core.App, job *core.Record, policy Policy) (RetailerSnapshot, error) {
	if err := policy.Validate(); err != nil {
		return RetailerSnapshot{}, err
	}
	pages, at, err := checkRetailerPages(app, job, policy.SectionIDs())
	if err != nil {
		return RetailerSnapshot{}, err
	}
	observations, err := Observations(app, job, store.WhiteWind)
	if err != nil {
		return RetailerSnapshot{}, err
	}
	if len(observations) == 0 {
		return RetailerSnapshot{}, errors.New("retailer run has no observations")
	}
	cards, err := readRetailerCards(observations, pages, policy)
	if err != nil {
		return RetailerSnapshot{}, err
	}
	result := RetailerSnapshot{
		RunID: job.GetString("runId"), ObservedAt: at, Offers: consolidateRetailerOffers(cards, pages),
	}
	return result, nil
}

type retailerCard struct {
	observation Observation
	page        retailerPage
	card        card
}

type sectionSKU struct {
	section string
	sku     string
}

func readRetailerCards(observations []Observation, pages map[string]retailerPage, policy Policy) ([]retailerCard, error) {
	cities := make(map[string]bool, len(policy.Cities))
	for _, city := range policy.Cities {
		cities[city.ID] = true
	}
	cards := make([]retailerCard, 0, len(observations))
	bySKU := make(map[sectionSKU][]int)
	savedPerBatch := make(map[string]int, len(pages))
	for _, observation := range observations {
		page, exists := pages[observation.BatchID]
		sku := observation.Record.SKU
		savedPerBatch[observation.BatchID]++
		if !exists || !exact(sku) || savedPerBatch[observation.BatchID] > page.accepted {
			return nil, errors.New("retailer observation has no valid receipt or SKU")
		}
		card, err := readCard(observation, page.section, policy.Sections[page.section], cities)
		if err != nil {
			return nil, fmt.Errorf("retailer receipt %q SKU %q: %w", page.batchID, sku, err)
		}
		key := sectionSKU{section: page.section, sku: sku}
		bySKU[key] = append(bySKU[key], len(cards))
		cards = append(cards, retailerCard{observation: observation, page: page, card: card})
	}

	// T002 commits the checkpoints and accepted counts atomically with the
	// observations. It stores a repeated checksum and timestamp only once.
	// A later page's stock issue may therefore refer to an earlier card.
	for id, page := range pages {
		duplicateSlots := page.accepted - savedPerBatch[id]
		for _, issue := range page.issues {
			if issue.Code != "stock_unconfirmed" {
				continue
			}
			indexes := bySKU[sectionSKU{section: page.section, sku: issue.SKU}]
			if flagUnconfirmedStock(cards, indexes, page.sequence) {
				continue
			}
			if duplicateSlots == 0 || !flagEarlierStock(cards, indexes, page.sequence) {
				return nil, fmt.Errorf("retailer page %q has a stock issue without a card for SKU %q", page.batchID, issue.SKU)
			}
			duplicateSlots--
		}
	}
	return cards, nil
}

func flagUnconfirmedStock(cards []retailerCard, indexes []int, sequence int) bool {
	found := false
	for _, i := range indexes {
		if cards[i].page.sequence == sequence {
			cards[i].card.projection.StockComplete = false
			found = true
		}
	}
	return found
}

func flagEarlierStock(cards []retailerCard, indexes []int, sequence int) bool {
	found := false
	for _, i := range indexes {
		if cards[i].page.sequence < sequence {
			cards[i].card.projection.StockComplete = false
			found = true
		}
	}
	return found
}

func consolidateRetailerOffers(cards []retailerCard, pages map[string]retailerPage) []Offer {
	bySKU := make(map[string]Offer)
	for _, page := range pages {
		for _, issue := range page.issues {
			if issue.Code == "card_unavailable" {
				offer := bySKU[issue.SKU]
				offer.SKU = issue.SKU
				offer.Sections = append(offer.Sections, page.section)
				offer.Exclusion = issue.Code
				bySKU[issue.SKU] = offer
			}
		}
	}
	slices.SortFunc(cards, func(left, right retailerCard) int {
		a, b := left.observation, right.observation
		return cmp.Or(a.Time.Compare(b.Time), cmp.Compare(a.Record.Checksum, b.Record.Checksum), cmp.Compare(a.ID, b.ID))
	})

	byUID, byURL := make(map[string]string), make(map[string]string)
	links := make(map[string]card)
	conflicts := make(map[string]string)
	for _, entry := range cards {
		observation, current := entry.observation, entry.card
		sku := observation.Record.SKU
		offer := bySKU[sku]
		if prior, found := links[sku]; found {
			if conflicts[sku] == "" {
				switch {
				case prior.uid != current.uid || prior.projection.URL != current.projection.URL:
					conflicts[sku] = "retailer_link_conflict"
				case offer.Model() != observation.Record.Model || prior.projection.Category != current.projection.Category ||
					sameTimeConflict(prior, current):
					conflicts[sku] = "retailer_observation_conflict"
				}
			}
			if prior.projection.ObservedAt.Equal(current.projection.ObservedAt) {
				current.projection.StockComplete = current.projection.StockComplete && prior.projection.StockComplete
			}
		}
		trackSharedIdentity(byUID, conflicts, current.uid, sku)
		trackSharedIdentity(byURL, conflicts, current.projection.URL, sku)
		links[sku] = current
		offer.SKU, offer.Exclusion = sku, ""
		offer.Sections = append(offer.Sections, entry.page.section)
		offer.Observations = append(offer.Observations, observation.ID)
		offer.Observation, offer.Projection = observation, current.projection
		bySKU[sku] = offer
	}

	models := make(map[store.ModelKey]store.ModelIdentity)
	ambiguous := make(map[store.ModelKey]bool)
	for sku, offer := range bySKU {
		model := offer.Model()
		if conflicts[sku] != "" || offer.Exclusion != "" || !exactModel(model) {
			continue
		}
		if previous, found := models[model.ModelKey]; found && previous != model {
			ambiguous[model.ModelKey] = true
		}
		models[model.ModelKey] = model
	}

	result := make([]Offer, 0, len(bySKU))
	for sku, offer := range bySKU {
		slices.Sort(offer.Sections)
		offer.Sections = slices.Compact(offer.Sections)
		if offer.Exclusion == "" {
			switch model := offer.Model(); {
			case conflicts[sku] != "":
				offer.Exclusion = conflicts[sku]
			case !exactModel(model):
				offer.Exclusion = "incomplete_exact_identity"
			case ambiguous[model.ModelKey]:
				offer.Exclusion = "ambiguous_exact_identity"
			}
		}
		result = append(result, offer)
	}
	slices.SortFunc(result, func(a, b Offer) int { return cmp.Compare(a.SKU, b.SKU) })
	return result
}

func sameTimeConflict(prior, current card) bool {
	first, second := prior.projection, current.projection
	if !first.ObservedAt.Equal(second.ObservedAt) {
		return false
	}
	first.StockComplete, second.StockComplete = false, false
	if !reflect.DeepEqual(first, second) {
		return true
	}
	if bytes.Equal(prior.fields, current.fields) {
		return false
	}
	left, leftErr := comparableRetailerFields(prior.fields)
	right, rightErr := comparableRetailerFields(current.fields)
	return leftErr != nil || rightErr != nil || !bytes.Equal(left, right)
}

func trackSharedIdentity(owners, conflicts map[string]string, identifier, sku string) {
	if owner, exists := owners[identifier]; !exists {
		owners[identifier] = sku
	} else if owner != sku {
		conflicts[owner], conflicts[sku] = "retailer_shared_identity", "retailer_shared_identity"
	}
}

func exactModel(model store.ModelIdentity) bool {
	return exact(model.ManufacturerCode) && exact(model.Revision) && exact(model.Brand) && exact(model.Variant)
}

type card struct {
	uid        string
	fields     json.RawMessage
	projection query.Projection
}

func readCard(observation Observation, section, category string, cities map[string]bool) (card, error) {
	var payload struct {
		SKU      string          `json:"sku"`
		UID      string          `json:"uid"`
		Category string          `json:"category"`
		Title    string          `json:"title"`
		URL      string          `json:"url"`
		PriceKzt *int64          `json:"priceKzt"`
		Fields   json.RawMessage `json:"fields"`
		Images   []struct {
			URL string `json:"url"`
		} `json:"images"`
		Stocks []struct {
			CityID    string `json:"cityId"`
			Quantity  *int64 `json:"quantity"`
			Available *bool  `json:"available"`
			PriceKzt  *int64 `json:"priceKzt"`
		} `json:"stocks"`
	}
	if err := json.Unmarshal(observation.Record.Payload, &payload); err != nil {
		return card{}, err
	}
	canonical := canonicalOfferURL(payload.URL)
	if payload.SKU != observation.Record.SKU || payload.Category != section || !exact(payload.UID) ||
		strings.TrimSpace(payload.Title) == "" || canonical == "" || !validPrice(payload.PriceKzt) {
		return card{}, errors.New("invalid retailer card identity, link or price")
	}
	projection := query.Projection{
		SKU: payload.SKU, Category: category, Title: payload.Title, URL: canonical, ObservedAt: observation.Time,
		PriceKzt: payload.PriceKzt, Images: make([]string, 0, len(payload.Images)), StockComplete: true,
	}
	if code := observation.Record.Model.ManufacturerCode; code != "" {
		projection.ManufacturerCode = &code
	}
	images := make(map[string]bool, len(payload.Images))
	for _, image := range payload.Images {
		if !retailerURL(image.URL, "/upload/", "shop.kz", "static.shop.kz") || images[image.URL] {
			return card{}, errors.New("invalid or duplicate retailer photo link")
		}
		images[image.URL] = true
		projection.Images = append(projection.Images, image.URL)
	}
	seen := make(map[string]bool, len(payload.Stocks))
	for _, stock := range payload.Stocks {
		if !cities[stock.CityID] || seen[stock.CityID] || !validPrice(stock.PriceKzt) ||
			(stock.Quantity != nil && (*stock.Quantity < 0 || stock.Available != nil && *stock.Available != (*stock.Quantity > 0))) {
			return card{}, errors.New("invalid, conflicting or duplicate city stock")
		}
		seen[stock.CityID] = true
		switch {
		case stock.Quantity != nil && *stock.Quantity > 0, stock.Available != nil && *stock.Available:
			projection.CityOffers = append(projection.CityOffers, query.CityOffer{CityID: stock.CityID, PriceKzt: stock.PriceKzt})
		case stock.Quantity == nil && stock.Available == nil:
			projection.StockComplete = false
		}
	}
	projection.StockComplete = projection.StockComplete && len(seen) == len(cities)
	slices.SortFunc(projection.CityOffers, func(a, b query.CityOffer) int { return cmp.Compare(a.CityID, b.CityID) })
	return card{uid: payload.UID, fields: payload.Fields, projection: projection}, nil
}

func canonicalOfferURL(raw string) string {
	parsed, err := url.Parse(raw)
	const prefix = "/offer/"
	if err != nil || !exact(raw) || parsed.Scheme != "https" || !strings.EqualFold(parsed.Host, "shop.kz") ||
		parsed.User != nil || !strings.HasPrefix(parsed.EscapedPath(), prefix) || parsed.Path == prefix ||
		path.Clean(parsed.Path) != strings.TrimSuffix(parsed.Path, "/") || strings.ContainsRune(parsed.Path, '\\') {
		return ""
	}
	return "https://shop.kz" + parsed.EscapedPath()
}

func comparableRetailerFields(raw json.RawMessage) (json.RawMessage, error) {
	var fields []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	for _, field := range fields {
		var source string
		if err := json.Unmarshal(field["source"], &source); err != nil {
			return nil, err
		}
		if link := canonicalOfferURL(source); link != "" && link != source {
			value, err := json.Marshal(link)
			if err != nil {
				return nil, err
			}
			field["source"] = value
		}
	}
	return json.Marshal(fields)
}

func retailerURL(raw, prefix string, hosts ...string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && strings.TrimSpace(raw) == raw && parsed.Scheme == "https" &&
		parsed.User == nil && parsed.Fragment == "" && strings.HasPrefix(parsed.Path, prefix) && parsed.Path != prefix &&
		slices.Contains(hosts, strings.ToLower(parsed.Host))
}

func validPrice(price *int64) bool {
	return price == nil || (*price >= 0 && *price <= 1<<53-1)
}
