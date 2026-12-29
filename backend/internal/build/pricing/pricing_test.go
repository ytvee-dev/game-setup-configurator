package pricing

import (
	"encoding/json"
	"errors"
	"testing"
)

func tenge(value int64) *int64 { return &value }

func TestCalculate(t *testing.T) {
	ownGPU := Line{Quantity: 1, Owned: true, Offer: Offer{CanMarkOwned: true, PriceKzt: tenge(250_000)}}
	unavailable := Line{Quantity: 1, Offer: Offer{PriceKzt: tenge(20_000)}}
	unknownPrice := Line{Quantity: 1, Offer: Offer{Selectable: true}}
	memory := Line{Quantity: 1, Offer: Offer{Selectable: true, PriceKzt: tenge(20_000)}}
	cpu := Line{Quantity: 1, Offer: Offer{Selectable: true, PriceKzt: tenge(75_000)}}
	free := Line{Quantity: 1, Offer: Offer{Selectable: true, PriceKzt: tenge(0)}}
	twoKits := Line{Quantity: 2, Offer: Offer{Selectable: true, PriceKzt: tenge(30_000)}}
	maxPrice := Line{Quantity: 1, Offer: Offer{Selectable: true, PriceKzt: tenge(maxSafeJSONInteger)}}

	cases := []struct {
		name   string
		lines  []Line
		budget *int64
		want   string
	}{
		{"empty", nil, tenge(70_000), `{"knownTotalKzt":null,"incompletePrice":false,"overBudgetKzt":null}`},
		{"UI-08 own GPU", []Line{ownGPU}, tenge(70_000), `{"knownTotalKzt":0,"incompletePrice":false,"overBudgetKzt":0}`},
		{"UI-09 missing price", []Line{unknownPrice}, tenge(70_000), `{"knownTotalKzt":null,"incompletePrice":true,"overBudgetKzt":null}`},
		{"UI-09 partial above budget", []Line{unknownPrice, cpu}, tenge(70_000), `{"knownTotalKzt":75000,"incompletePrice":true,"overBudgetKzt":null}`},
		{"UI-09 complete after refresh", []Line{memory, cpu}, tenge(70_000), `{"knownTotalKzt":95000,"incompletePrice":false,"overBudgetKzt":25000}`},
		{"UI-10 unavailable price excluded", []Line{ownGPU, unavailable, cpu}, nil, `{"knownTotalKzt":75000,"incompletePrice":true,"overBudgetKzt":null}`},
		{"own rows do not imply a known purchase", []Line{ownGPU, unavailable}, nil, `{"knownTotalKzt":null,"incompletePrice":true,"overBudgetKzt":null}`},
		{"known zero in partial subtotal", []Line{free, unknownPrice}, tenge(0), `{"knownTotalKzt":0,"incompletePrice":true,"overBudgetKzt":null}`},
		{"two purchasable kits without budget", []Line{twoKits}, nil, `{"knownTotalKzt":60000,"incompletePrice":false,"overBudgetKzt":null}`},
		{"equal to budget", []Line{memory}, tenge(20_000), `{"knownTotalKzt":20000,"incompletePrice":false,"overBudgetKzt":0}`},
		{"largest exact total with explicit zero budget", []Line{maxPrice}, tenge(0), `{"knownTotalKzt":9007199254740991,"incompletePrice":false,"overBudgetKzt":9007199254740991}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			totals, err := Calculate(tc.lines, tc.budget)
			if err != nil {
				t.Fatal(err)
			}
			got, err := json.Marshal(totals)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Fatalf("totals = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestCalculateRejectsInvalidNumbers(t *testing.T) {
	maxPrice := Line{Quantity: 1, Offer: Offer{Selectable: true, PriceKzt: tenge(maxSafeJSONInteger)}}
	doubleMax := maxPrice
	doubleMax.Quantity = 2
	cases := []struct {
		name   string
		lines  []Line
		budget *int64
		want   error
	}{
		{"invalid quantity", []Line{{Quantity: 0, Owned: true}}, nil, ErrInvalidQuantity},
		{"negative price", []Line{{Quantity: 1, Offer: Offer{Selectable: true, PriceKzt: tenge(-1)}}}, nil, ErrInvalidPrice},
		{"negative budget", nil, tenge(-1), ErrInvalidBudget},
		{"extended total overflow", []Line{doubleMax}, nil, ErrTotalOverflow},
		{"aggregate overflow", []Line{maxPrice, maxPrice}, nil, ErrTotalOverflow},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Calculate(tc.lines, tc.budget)
			if !errors.Is(err, tc.want) || got != (Totals{}) {
				t.Fatalf("Calculate returned %+v, %v, want zero result and %v", got, err, tc.want)
			}
		})
	}
}

func TestSetOwnedMixedMemoryKits(t *testing.T) {
	kit := Line{Quantity: 1, Offer: Offer{Selectable: true, CanMarkOwned: true, PriceKzt: tenge(30_000)}}
	ownedKit, err := SetOwned(kit, true)
	if err != nil || !ownedKit.Owned || ownedKit.Quantity != 1 || ownedKit.Offer != kit.Offer {
		t.Fatalf("ownership changed other kit data or failed: %+v, %v", ownedKit, err)
	}
	totals, err := Calculate([]Line{kit, ownedKit}, nil)
	if err != nil || totals.KnownTotalKzt == nil || *totals.KnownTotalKzt != 30_000 || totals.IncompletePrice {
		t.Fatalf("UI-03 mixed kit totals = %+v, %v", totals, err)
	}
}

func TestSetOwnedUsesCurrentOffer(t *testing.T) {
	cases := []struct {
		name    string
		line    Line
		owned   bool
		wantErr error
	}{
		{"UI-04 missing model", Line{Quantity: 1}, true, ErrCannotMarkOwned},
		{"UI-04 known sold-out model", Line{Quantity: 1, Offer: Offer{CanMarkOwned: true}}, true, nil},
		{"UI-08 sold out with stale price", Line{Quantity: 1, Owned: true, Offer: Offer{CanMarkOwned: true, PriceKzt: tenge(200_000)}}, false, ErrNotAvailable},
		{"UI-08 unconfirmed stock", Line{Quantity: 1, Owned: true, Offer: Offer{CanMarkOwned: true}}, false, ErrNotAvailable},
		{"restored row with no current model", Line{Quantity: 1, Owned: true}, false, ErrNotAvailable},
		{"confirmed stock with unknown price", Line{Quantity: 1, Owned: true, Offer: Offer{Selectable: true, CanMarkOwned: true}}, false, nil},
		{"ownership unchanged", Line{Quantity: 1, Owned: true}, true, nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SetOwned(tc.line, tc.owned)
			want := tc.line
			if tc.wantErr == nil {
				want.Owned = tc.owned
			}
			if !errors.Is(err, tc.wantErr) || got != want {
				t.Fatalf("SetOwned = %+v, %v; want %+v, %v", got, err, want, tc.wantErr)
			}
		})
	}
}
