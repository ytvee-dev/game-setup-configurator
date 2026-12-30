package query

import (
	"slices"
	"time"
)

type Product struct {
	SKU              string            `json:"sku"`
	Category         string            `json:"category"`
	Title            string            `json:"title"`
	ManufacturerCode *string           `json:"manufacturerCode"`
	URL              string            `json:"url"`
	Images           []string          `json:"images"`
	PriceKzt         *int64            `json:"priceKzt"`
	Availability     string            `json:"availability"`
	Cities           []string          `json:"cities"`
	ObservedAt       time.Time         `json:"observedAt"`
	Selectable       bool              `json:"selectable"`
	CanMarkOwned     bool              `json:"canMarkOwned"`
	Reason           *string           `json:"reason"`
	EstimateOnly     bool              `json:"estimateOnly,omitzero"`
	ReviewRequired   bool              `json:"reviewRequired,omitzero"`
	Specs            map[string]string `json:"specs,omitempty"`
}

func (projection Projection) forCity(cityID string) Product {
	product := Product{
		SKU:              projection.SKU,
		Category:         projection.Category,
		Title:            projection.Title,
		ManufacturerCode: projection.ManufacturerCode,
		URL:              projection.URL,
		Images:           projection.Images,
		PriceKzt:         projection.PriceKzt,
		Cities:           make([]string, 0, len(projection.CityOffers)),
		ObservedAt:       projection.ObservedAt.UTC(),
		CanMarkOwned:     true,
		EstimateOnly:     projection.EstimateOnly,
		ReviewRequired:   projection.ReviewRequired,
		Specs:            projection.Specs,
	}
	if product.Images == nil {
		product.Images = []string{}
	}
	if projection.EstimateOnly {
		product.Selectable = !projection.SoldOut && product.PriceKzt != nil && *product.PriceKzt > 0
		if projection.SoldOut {
			product.Availability = "unavailable"
		} else {
			product.Availability = "unknown"
			if !product.Selectable {
				product.Reason = new("Цена не подтверждена")
			}
		}
		return product
	}
	for _, offer := range projection.CityOffers {
		product.Cities = append(product.Cities, offer.CityID)
		if offer.CityID == cityID {
			product.Availability = "local"
			product.PriceKzt = offer.PriceKzt
		}
	}
	slices.Sort(product.Cities)
	switch {
	case product.Availability == "local":
		product.Selectable = true
	case len(product.Cities) > 0 && cityID == "":
		product.Availability = "national"
		product.Selectable = true
	case len(product.Cities) > 0:
		product.Availability = "delivery"
		product.Selectable = true
	case projection.StockComplete:
		product.Availability = "unavailable"
		reason := "Нет в продаже"
		product.Reason = &reason
	default:
		product.Availability = "unknown"
		reason := "Наличие не подтверждено"
		product.Reason = &reason
	}
	if product.Selectable && (product.PriceKzt == nil || *product.PriceKzt <= 0) {
		product.Selectable = false
		reason := "Цена не подтверждена"
		product.Reason = &reason
	}
	return product
}
