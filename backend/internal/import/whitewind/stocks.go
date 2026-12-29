package whitewind

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"slices"
	"strconv"
)

type stock struct {
	CityID    string `json:"cityId"`
	Quantity  *int   `json:"quantity"`
	PriceKzt  *int   `json:"priceKzt"`
	Available *bool  `json:"available,omitempty"`
}

type branch struct {
	StoreID       int             `json:"StoreID"`
	StoreLocation int             `json:"StoreLocation"`
	Quantity      json.RawMessage `json:"Quantity"`
	PriceKzt      json.RawMessage `json:"PriceKzt"`
}

func (retailer retailer) stocks(ctx context.Context, base *url.URL, productID, block, section string) ([]stock, error) {
	byCity := make(map[string][]branch)
	var ids []string
	for _, id := range retailer.cities {
		if _, found := byCity[id]; !found {
			ids = append(ids, id)
			byCity[id] = nil
		}
	}
	slices.Sort(ids)
	result := make([]stock, len(ids))
	for i, id := range ids {
		result[i].CityID = id
	}
	if block == "" || section == "" {
		return result, errors.New("product has no confirmed stock request parameters")
	}
	target := base.ResolveReference(&url.URL{Path: "/include/ajax.php"})
	target.RawQuery = url.Values{
		"items[0]": {productID}, "ib": {block}, "section_id": {section}, "action": {"getProductStores"}, "type": {"ajax_store_action"},
	}.Encode()
	raw, err := retailer.fetch(ctx, target, nil)
	if err != nil {
		return result, err
	}
	var response struct {
		Code   int `json:"Code"`
		Stores []struct {
			ID     int      `json:"ID"`
			Stores []branch `json:"Stores"`
		} `json:"Stores"`
	}
	if err := json.Unmarshal(raw, &response); err != nil || response.Code != 1 {
		return result, errors.New("retailer did not confirm city stocks")
	}
	var matched bool
	var unmapped bool
	for _, product := range response.Stores {
		if strconv.Itoa(product.ID) != productID {
			continue
		}
		matched = true
		for _, item := range product.Stores {
			city, ok := retailer.cities[strconv.Itoa(item.StoreLocation)]
			if !ok || item.StoreID <= 0 {
				unmapped = true
				continue
			}
			byCity[city] = append(byCity[city], item)
		}
	}
	if !matched {
		return result, errors.New("stock response did not contain the requested product")
	}
	var invalid bool
	for i, id := range ids {
		if len(byCity[id]) == 0 {
			continue
		}
		city, err := combineBranches(id, byCity[id])
		if err != nil {
			invalid = true
			continue
		}
		result[i] = city
	}
	if unmapped || invalid {
		return result, errors.New("some retailer stock entries could not be confirmed")
	}
	return result, nil
}

func combineBranches(id string, branches []branch) (stock, error) {
	result := stock{CityID: id}
	seen := make(map[int]branch)
	total := 0
	knownQuantity, samePrice := true, true
	var price *int
	for _, item := range branches {
		if previous, ok := seen[item.StoreID]; ok {
			if string(previous.Quantity) != string(item.Quantity) || string(previous.PriceKzt) != string(item.PriceKzt) {
				return result, errors.New("conflicting stock entries for the same branch")
			}
			continue
		}
		seen[item.StoreID] = item
		quantity := nonNegative(identifier(item.Quantity), true)
		if quantity == nil {
			if len(item.Quantity) != 0 && string(item.Quantity) != "null" {
				return result, errors.New("invalid stock quantity")
			}
			knownQuantity = false
		} else {
			if total > math.MaxInt-*quantity {
				return result, errors.New("stock quantity overflow")
			}
			total += *quantity
		}
		branchPrice := nonNegative(identifier(item.PriceKzt), true)
		if branchPrice == nil {
			samePrice = false
		} else if price == nil {
			price = branchPrice
		} else if *branchPrice != *price {
			samePrice = false
		}
	}
	if knownQuantity {
		result.Quantity = &total
	}
	if knownQuantity || total > 0 {
		available := total > 0
		result.Available = &available
	}
	if samePrice {
		result.PriceKzt = price
	}
	return result, nil
}
