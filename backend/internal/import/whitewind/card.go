package whitewind

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gocolly/colly/v2"
)

type record struct {
	SKU              string  `json:"sku"`
	Category         string  `json:"category"`
	Title            string  `json:"title"`
	ManufacturerCode string  `json:"manufacturerCode"`
	URL              string  `json:"url"`
	Images           []image `json:"images"`
	PriceKzt         *int    `json:"priceKzt"`
	ObservedAt       string  `json:"observedAt"`
	UID              string  `json:"uid"`
	Brand            string  `json:"brand"`
	Variant          string  `json:"variant"`
	Revision         string  `json:"revision"`
	Fields           []field `json:"fields"`
	Stocks           []stock `json:"stocks"`
	Listing          listing `json:"listing"`
}

type field struct {
	Section    string   `json:"section"`
	Order      int      `json:"order"`
	Name       string   `json:"name"`
	Value      string   `json:"value"`
	Unit       *string  `json:"unit"`
	Source     string   `json:"source"`
	ObservedAt string   `json:"observedAt"`
	Items      []string `json:"items,omitempty"`
	Links      []string `json:"links,omitempty"`
}

type image struct {
	URL     string  `json:"url"`
	Main    bool    `json:"main"`
	Caption *string `json:"caption"`
	Width   *int    `json:"width"`
	Height  *int    `json:"height"`
}

type product struct {
	SKU, ID, Brand, Variant string
	Price                   *int
}

type cardData struct {
	record       record
	stockBlock   string
	stockSection string
}

// The historic demo documents the retailer's product payload and the stock request keys.
var stockParameters = regexp.MustCompile(`"PRODUCT"\s*:\s*\{\s*"ID"\s*:\s*"?(\d+)"?\s*,\s*"IBLOCK_ID"\s*:\s*"?(\d+)"?\s*,\s*"SECTION_ID"\s*:\s*"?(\d+)"?`)

func readProduct(raw string, listing bool) (product, error) {
	var data struct {
		SKU     json.RawMessage `json:"item_id"`
		ID      json.RawMessage `json:"product_id"`
		Brand   string          `json:"item_brand"`
		Variant string          `json:"item_variant"`
		Price   json.RawMessage `json:"price"`
	}
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		// The demo encountered unescaped title/variant quotes after the identifiers.
		prefix, _, ok := strings.Cut(raw, `,"item_name":`)
		if !listing || !ok || json.Unmarshal([]byte(prefix+"}"), &data) != nil {
			return product{}, err
		}
	}
	sku, id := identifier(data.SKU), identifier(data.ID)
	if sku == "" || id == "" || nonNegative(id, false) == nil {
		return product{}, errors.New("retailer product identity is missing")
	}
	return product{SKU: sku, ID: id, Brand: data.Brand, Variant: data.Variant, Price: nonNegative(identifier(data.Price), true)}, nil
}

func identifier(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	if raw[0] == '"' {
		var value string
		if json.Unmarshal(raw, &value) == nil {
			return strings.TrimSpace(value)
		}
		return ""
	}
	if nonNegative(string(raw), true) != nil {
		return string(raw)
	}
	return ""
}

func nonNegative(raw string, allowZero bool) *int {
	if raw == "" || strings.ContainsFunc(raw, func(char rune) bool { return char < '0' || char > '9' }) {
		return nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value == 0 && !allowZero {
		return nil
	}
	return &value
}

func (retailer retailer) card(ctx context.Context, section string, entry listingEntry, observedAt string) (cardData, error) {
	base, err := url.Parse(entry.URL)
	if err != nil {
		return cardData{}, err
	}
	data := cardData{record: record{
		SKU: entry.SKU, Category: section, Title: entry.Title, URL: entry.URL, ObservedAt: observedAt,
		Images: []image{}, Fields: []field{}, Listing: entry.listing,
	}}
	var verified bool
	var mainURL string
	var malformedField bool
	response, err := retailer.fetch(ctx, base, func(root *colly.HTMLElement) {
		if title := strings.TrimSpace(root.DOM.Find("h1").First().Text()); title != "" {
			data.record.Title = title
		}
		root.ForEach(".bx-catalog-element[data-product]", func(_ int, element *colly.HTMLElement) {
			item, err := readProduct(element.Attr("data-product"), false)
			if err == nil && item.SKU == entry.SKU && item.ID == entry.product.ID {
				verified = true
				data.record.PriceKzt = item.Price
				data.record.Brand = item.Brand
				data.record.Variant = item.Variant
			}
		})
		root.ForEach(".dotted-item", func(_ int, element *colly.HTMLElement) {
			value, err := cardField(element, base, observedAt, len(data.record.Fields)+1)
			if err != nil {
				malformedField = true
				return
			}
			data.record.Fields = append(data.record.Fields, value)
		})
		mainURL = photoURL(base, root.ChildAttr("meta[property='og:image']", "content"))
		root.ForEach(".product-gallery a[href], [data-gallery] a[href], .product-gallery img, [data-gallery] img", func(_ int, element *colly.HTMLElement) {
			photo, ok := galleryImage(base, element)
			if ok {
				data.record.Images = addImage(data.record.Images, photo)
			}
		})
	})
	if err != nil {
		return cardData{}, err
	}
	if !verified || malformedField {
		return cardData{}, errors.New("unrecognized or incomplete product card")
	}
	data.record.setIdentity()
	for _, match := range stockParameters.FindAllSubmatch(response, -1) {
		if string(match[1]) == entry.product.ID {
			data.stockBlock, data.stockSection = string(match[2]), string(match[3])
			break
		}
	}
	if mainURL != "" && !slices.ContainsFunc(data.record.Images, func(photo image) bool { return photo.URL == mainURL }) {
		data.record.Images = append([]image{{URL: mainURL}}, data.record.Images...)
	}
	setMainImage(data.record.Images, mainURL)
	return data, nil
}

func cardField(element *colly.HTMLElement, base *url.URL, observedAt string, order int) (field, error) {
	name := strings.TrimSpace(element.DOM.Find(".dotted-item__title").First().Text())
	value := element.DOM.Find(".dotted-item__value").First()
	if name == "" || value.Length() == 0 {
		return field{}, errors.New("product field has no recognizable label or value container")
	}
	group := element.DOM.Closest(".dotted-section, [data-spec-group]")
	section := group.AttrOr("data-spec-group", "")
	if section == "" {
		section = strings.TrimSpace(group.ChildrenFiltered("h2, h3, h4, .dotted-section__title").First().Text())
	}
	unit := firstText(element.Attr("data-unit"), value.AttrOr("data-unit", ""), element.ChildText(".dotted-item__unit"), unitFromLabel(name))
	content := value.Clone()
	content.Find(".dotted-item, .dotted-item__unit").Remove()
	content.Find("br").ReplaceWithHtml("\n")
	content.Find("li").AfterHtml("\n")
	item := field{Section: section, Order: order, Name: name, Value: strings.TrimSpace(content.Text()),
		Unit: nonBlank(unit), Source: base.String(), ObservedAt: observedAt}
	items := content.Find("li")
	for i := range items.Length() {
		item.Items = append(item.Items, strings.TrimSpace(items.Eq(i).Text()))
	}
	anchors := content.Find("a[href]")
	for i := range anchors.Length() {
		href, err := base.Parse(anchors.Eq(i).AttrOr("href", ""))
		if err == nil && (href.Scheme == "https" || href.Scheme == "http") && href.User == nil {
			item.Links = append(item.Links, href.String())
		}
	}
	return item, nil
}

func unitFromLabel(name string) string {
	separator := strings.LastIndexByte(name, ',')
	if separator == -1 {
		return ""
	}
	unit := strings.Trim(strings.TrimSpace(name[separator+1:]), ":")
	switch unit {
	case "мм", "см", "м", "г", "кг", "Вт", "В", "А", "МГц", "ГГц", "МТ/с", "МБ", "ГБ", "ТБ", "МБ/с", "Гбайт/с", "Гбит/с", "обор./мин.", "дБ", "нм", "бит", "часов":
		return unit
	default:
		return ""
	}
}

func (entry *record) setIdentity() {
	entry.UID = entry.identity("", "uid товара")
	entry.ManufacturerCode = entry.identity("", "код производителя", "артикул производителя")
	entry.Brand = entry.identity(entry.Brand, "производитель", "бренд")
	entry.Variant = entry.identity(entry.Variant, "вариант", "модификация")
	entry.Revision = entry.identity("", "ревизия")
}

func (entry record) identity(fallback string, labels ...string) string {
	var identity string
	for _, field := range entry.Fields {
		label := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(field.Name, ":")))
		if !slices.Contains(labels, label) || field.Value == "" || field.Value == "–" || field.Value == "—" || field.Value == "-" {
			continue
		}
		if identity != "" && identity != field.Value {
			return ""
		}
		identity = field.Value
	}
	return firstText(identity, fallback)
}

func photoURL(base *url.URL, raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	photo, err := base.Parse(strings.TrimSpace(raw))
	if err != nil || photo.Scheme != "https" || photo.User != nil ||
		(!strings.EqualFold(photo.Host, "shop.kz") && !strings.EqualFold(photo.Host, "static.shop.kz")) ||
		!strings.HasPrefix(photo.Path, "/upload/") || photo.Path == "/upload/" {
		return ""
	}
	photo.Fragment = ""
	return photo.String()
}

func galleryImage(base *url.URL, element *colly.HTMLElement) (image, bool) {
	if element.Name == "img" && element.DOM.ParentsFiltered("a[href]").Length() > 0 {
		return image{}, false
	}
	source := element.Attr("href")
	caption := element.Attr("data-caption")
	width := nonNegative(element.Attr("data-width"), false)
	height := nonNegative(element.Attr("data-height"), false)
	if element.Name == "img" {
		source = firstText(element.Attr("data-src"), element.Attr("src"))
		caption = firstText(caption, element.Attr("alt"))
		width = nonNegative(firstText(element.Attr("data-width"), element.Attr("width")), false)
		height = nonNegative(firstText(element.Attr("data-height"), element.Attr("height")), false)
	} else {
		caption = firstText(caption, element.Attr("title"), element.ChildAttr("img", "alt"))
	}
	photo := image{URL: photoURL(base, source), Caption: nonBlank(caption), Width: width, Height: height,
		Main: element.Attr("data-main") == "true"}
	return photo, photo.URL != ""
}

func addImage(images []image, photo image) []image {
	for i := range images {
		if images[i].URL != photo.URL {
			continue
		}
		images[i].Main = images[i].Main || photo.Main
		if images[i].Caption == nil {
			images[i].Caption = photo.Caption
		}
		if images[i].Width == nil {
			images[i].Width = photo.Width
		}
		if images[i].Height == nil {
			images[i].Height = photo.Height
		}
		return images
	}
	return append(images, photo)
}

func setMainImage(images []image, openGraph string) {
	main := slices.IndexFunc(images, func(photo image) bool { return photo.Main })
	if main == -1 {
		main = slices.IndexFunc(images, func(photo image) bool { return photo.URL == openGraph })
	}
	if main == -1 {
		main = 0
	}
	for i := range images {
		images[i].Main = i == main
	}
}

func nonBlank(raw string) *string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	return &raw
}

func firstText(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
