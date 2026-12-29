package connectivity

import (
	"cmp"
	"slices"
)

type wifiPath struct {
	adapter   *Adapter
	builtin   bool
	bluetooth bool
	resources []string
	price     int64
}

func wifiPaths(in Input) []wifiPath {
	builtin := radioMatches(in.BoardRadio, in.WiFi)
	builtinBluetooth := in.BoardRadio != nil && in.BoardRadio.Bluetooth
	base := wifiPath{builtin: builtin, bluetooth: builtinBluetooth}
	var paths []wifiPath
	if !in.WiFi.Required || builtin {
		paths = append(paths, base)
	}

	adapters := slices.Clone(in.Adapters)
	slices.SortFunc(adapters, func(a, b Adapter) int {
		if a.Existing != b.Existing {
			if a.Existing {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(price(a), price(b)), cmp.Compare(a.ID, b.ID))
	})
	hasExisting := slices.ContainsFunc(adapters, func(a Adapter) bool { return a.Existing })
	if hasExisting {
		paths = nil
	}
	for i := range adapters {
		adapter := &adapters[i]
		matches := !in.WiFi.BuiltinOnly && radioMatches(&adapter.Radio, in.WiFi)
		if !adapter.Existing && (!in.WiFi.Required || builtin || !matches || adapter.PriceKZT == nil) {
			continue
		}
		if in.WiFi.Required && !builtin && !matches {
			continue
		}
		path := base
		path.adapter = adapter
		path.price = price(*adapter)
		if adapter.USB != nil {
			path.bluetooth = builtinBluetooth || adapter.Radio.Bluetooth
			paths = append(paths, path)
			continue
		}
		slots := slices.Clone(adapter.Slots)
		slices.Sort(slots)
		for _, slot := range slots {
			path.resources = []string{slot}
			path.bluetooth = builtinBluetooth || (adapter.Radio.Bluetooth && adapter.BluetoothHeaderKind == "")
			paths = append(paths, path)
			if path.bluetooth || !adapter.Radio.Bluetooth {
				continue
			}
			for _, header := range ordered(in.Headers, func(h Header) string { return h.ID }) {
				if header.Kind == adapter.BluetoothHeaderKind {
					withBluetooth := path
					withBluetooth.resources = []string{slot, header.ID}
					withBluetooth.bluetooth = true
					paths = append(paths, withBluetooth)
				}
			}
		}
	}
	return paths
}

func price(adapter Adapter) int64 {
	if adapter.Existing || adapter.PriceKZT == nil {
		return 0
	}
	return *adapter.PriceKZT
}

func radioMatches(radio *Radio, need WiFiNeed) bool {
	if radio == nil || radio.Version < WiFi4 || radio.Version > WiFi7 || radio.Version < need.Minimum {
		return false
	}
	if need.Minimum == WiFi6E && !slices.Contains(radio.BandsMHz, 6000) {
		return false
	}
	for _, band := range need.BandsMHz {
		if !slices.Contains(radio.BandsMHz, band) {
			return false
		}
	}
	return true
}
