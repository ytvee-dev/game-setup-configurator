package connectivity

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
)

func rear(id string, connector Connector, modes ...int) Port {
	return Port{ID: id, Connector: connector, Modes: modes}
}

func wired(id string, minMbps int) Device {
	return Device{ID: id, USB: []USB{{Connector: TypeA, Modes: []int{480, 5000, 10000}, MinMbps: minMbps}}}
}

func evaluate(t *testing.T, input Input, want core.Status, cause string) Result {
	t.Helper()
	got, err := Evaluate(input)
	if err != nil || got.Status != want || got.Cause != cause {
		t.Fatalf("Evaluate = %+v, %v; want %s %q", got, err, want, cause)
	}
	return got
}

func TestT05WiFiRequirement(t *testing.T) {
	t.Run("T05-1 opt out or skip", func(t *testing.T) {
		price := int64(15000)
		adapters := []Adapter{{ID: "proposed", Radio: Radio{Version: WiFi7}, PriceKZT: &price}}
		for _, board := range []*Radio{nil, {Version: WiFi6}} {
			out := evaluate(t, Input{Complete: true, BoardRadio: board, Adapters: adapters}, core.Pass, "")
			if out.BoardRadio != board || out.Layout.AdapterID != "" {
				t.Fatalf("unexpected Wi-Fi inventory: %+v %+v", out, out.Layout)
			}
		}
	})
	t.Run("T05-2 empty socket", func(t *testing.T) {
		in := Input{Complete: true, WiFi: WiFiNeed{Required: true}, Headers: []Header{{ID: "wireless-socket", Kind: "m2-e"}}}
		evaluate(t, in, core.Conflict, "wifi_requirement")
		in.Complete = false
		evaluate(t, in, core.Unknown, "wifi_requirement")
	})
	t.Run("T05-3 and T05-4 USB Wi-Fi 6E and budget", func(t *testing.T) {
		price, remaining := int64(15000), int64(20000)
		in := Input{
			Complete: true, BoardRadio: &Radio{Version: WiFi6, BandsMHz: []int{2400, 5000}},
			WiFi: WiFiNeed{Required: true, Minimum: WiFi6E}, BudgetRemainingKZT: &remaining,
			RearPorts: []Port{rear("A", TypeA, 480), rear("B", TypeA, 5000)},
			Devices:   []Device{wired("camera", 5000)},
			Adapters: []Adapter{{
				ID: "wifi", Radio: Radio{Version: WiFi6E, BandsMHz: []int{2400, 5000, 6000}},
				USB: &USB{Connector: TypeA, Modes: []int{480, 5000}, MinMbps: 480}, PriceKZT: &price,
			}},
		}
		first := evaluate(t, in, core.Pass, "")
		second := evaluate(t, in, core.Pass, "")
		if first.Layout.AddedPriceKZT+500000 != 515000 || first.Layout.AdapterPortID != "A" ||
			first.Layout.Connections[0].PortID != "B" || *first.Layout.OverBudgetKZT != 0 ||
			!reflect.DeepEqual(first, second) {
			t.Fatalf("unstable assignment or cost: %+v", first.Layout)
		}
		in.Adapters[0].Radio.BandsMHz = []int{2400, 5000}
		evaluate(t, in, core.Conflict, "wifi_requirement")
		in.Adapters[0].Radio.BandsMHz = []int{2400, 5000, 6000}
		in.WiFi.BuiltinOnly = true
		evaluate(t, in, core.Conflict, "wifi_requirement")
		in.WiFi.BuiltinOnly = false
		remaining = 10000
		out := evaluate(t, in, core.Pass, "")
		if *out.Layout.OverBudgetKZT != 5000 {
			t.Fatalf("expected 5000 KZT excess, got %+v", out.Layout)
		}
		in.Adapters[0].Existing = true
		out = evaluate(t, in, core.Pass, "")
		if out.Layout.AddedPriceKZT != 0 || out.Layout.AdapterPortID != "A" {
			t.Fatalf("existing adapter double-counted: %+v", out.Layout)
		}
		in.RearPorts = in.RearPorts[1:]
		evaluate(t, in, core.Conflict, "usb_devices")
	})
	t.Run("T05-5 PCIe clearance and Bluetooth header", func(t *testing.T) {
		price := int64(15000)
		in := Input{
			Complete: true, WiFi: WiFiNeed{Required: true},
			Adapters: []Adapter{{ID: "wifi", Slots: []string{"pcie"}, PriceKZT: &price,
				Radio: Radio{Version: WiFi6, Bluetooth: true}, BluetoothHeaderKind: "usb2"}},
			Headers: []Header{{ID: "header", Kind: "usb2"}}, Disabled: []string{"pcie"},
		}
		evaluate(t, in, core.Conflict, "wifi_requirement")
		in.Disabled, in.Reserved = nil, []string{"header"}
		out := evaluate(t, in, core.Pass, "")
		if out.Layout.Bluetooth || out.Layout.AdapterID != "wifi" {
			t.Fatalf("radio was not separated from Bluetooth: %+v", out.Layout)
		}
		in.Devices = []Device{{ID: "mouse", Bluetooth: true}}
		evaluate(t, in, core.Conflict, "usb_devices")
		in.Reserved = nil
		out = evaluate(t, in, core.Pass, "")
		if !out.Layout.Bluetooth || !reflect.DeepEqual(out.Layout.Resources, []string{"header", "pcie"}) {
			t.Fatalf("Bluetooth header not reserved: %+v", out.Layout)
		}
	})
}

func TestT06USBAllocation(t *testing.T) {
	t.Run("T06-1 T06-2 and T06-7 panel uses one header", func(t *testing.T) {
		in := Input{
			Complete: true, Headers: []Header{{ID: "header", Kind: "19-pin", Modes: []int{480, 5000}}},
			RearPorts: []Port{rear("rear", TypeA, 480)},
			PanelCables: []PanelCable{
				{ID: "cable-A", HeaderKind: "19-pin", Ports: []Port{rear("front-A", TypeA, 480, 5000, 10000), rear("front-B", TypeA, 5000)}},
				{ID: "cable-C", HeaderKind: "type-e", Ports: []Port{rear("front-C", TypeC, 10000)}},
			},
		}
		out := evaluate(t, in, core.Pass, "")
		if len(out.Layout.Ports) != 3 || !reflect.DeepEqual(out.Layout.Resources, []string{"header"}) ||
			!reflect.DeepEqual(out.Layout.UnconnectedPanels, []PanelWarning{{CableID: "cable-C", Cause: "header_unavailable"}}) ||
			!reflect.DeepEqual(out.Layout.Ports[0].Modes, []int{480, 5000}) || out.Layout.Ports[0].Location != Front {
			t.Fatalf("incorrect panel grouping: %+v", out.Layout)
		}
		in.Reserved = []string{"header"}
		in.Devices = []Device{wired("camera", 480)}
		in.PanelCables = in.PanelCables[:1]
		out = evaluate(t, in, core.Pass, "")
		if len(out.Layout.Ports) != 1 || out.Layout.Connections[0].PortID != "rear" ||
			!reflect.DeepEqual(out.Layout.UnconnectedPanels, []PanelWarning{{CableID: "cable-A", Cause: "header_unavailable"}}) ||
			!reflect.DeepEqual(out.Layout.Resources, []string{"header", "rear"}) {
			t.Fatalf("required controller lost its resource: %+v", out.Layout)
		}
	})
	t.Run("T06-3 and T06-4 simultaneous usage", func(t *testing.T) {
		in := Input{
			Complete: true, RearPorts: []Port{rear("rear-fast", TypeA, 5000, 10000), rear("rear-slow", TypeA, 5000)},
			PanelCables: []PanelCable{{ID: "cable", HeaderKind: "19-pin", Ports: []Port{rear("front-slow", TypeA, 5000)}}},
			Headers:     []Header{{ID: "header", Kind: "19-pin", Modes: []int{5000}}},
			Devices:     []Device{wired("mouse", 480), wired("keyboard", 480), wired("storage", 10000)},
		}
		first := evaluate(t, in, core.Pass, "")
		slices.Reverse(in.Devices)
		slices.Reverse(in.RearPorts)
		second := evaluate(t, in, core.Pass, "")
		if !reflect.DeepEqual(first.Layout, second.Layout) || len(first.Layout.Connections) != 3 ||
			first.Layout.Connections[2].PortID != "rear-fast" || first.Layout.Connections[2].Mbps != 10000 {
			t.Fatalf("unstable constrained assignment: %+v and %+v", first.Layout, second.Layout)
		}
		in.Devices = append(in.Devices, wired("camera", 480))
		evaluate(t, in, core.Conflict, "usb_devices")
		in.Complete, in.Pending = false, true
		evaluate(t, in, core.Pending, "usb_devices")
	})
	t.Run("T06-5 shared receiver and Bluetooth", func(t *testing.T) {
		in := Input{
			Complete: true, RearPorts: []Port{rear("A", TypeA, 480)},
			Receivers: []Receiver{{ID: "receiver", USB: USB{Connector: TypeA}, Capacity: 2}},
			Devices:   []Device{{ID: "mouse", ReceiverIDs: []string{"receiver"}}, {ID: "keyboard", ReceiverIDs: []string{"receiver"}}},
		}
		out := evaluate(t, in, core.Pass, "")
		if len(out.Layout.Connections) != 2 || !reflect.DeepEqual(out.Layout.Resources, []string{"A"}) {
			t.Fatalf("receiver did not share a single port: %+v", out.Layout)
		}
		in.Receivers[0].Capacity = 1
		evaluate(t, in, core.Conflict, "usb_devices")
		in.BoardRadio = &Radio{Bluetooth: true}
		in.Devices[0].Bluetooth = true
		out = evaluate(t, in, core.Pass, "")
		if !out.Layout.Ports[0].Occupied || !out.Layout.Connections[1].Bluetooth {
			t.Fatalf("keyboard receiver was dropped: %+v", out.Layout)
		}
		in.Devices[1].Bluetooth = true
		out = evaluate(t, in, core.Pass, "")
		if out.Layout.Ports[0].Occupied {
			t.Fatalf("port was not released: %+v", out.Layout)
		}
	})
	t.Run("T06-6 free and working are separate", func(t *testing.T) {
		in := Input{
			Complete: true, RearPorts: []Port{rear("A", TypeA, 480), rear("B", TypeA, 480), rear("C", TypeA, 480), rear("D", TypeC, 480)},
			Devices: []Device{wired("mouse", 480), wired("keyboard", 480)}, PortNeeds: []PortNeed{{Connector: TypeA, Count: 2, Free: true}},
		}
		out := evaluate(t, in, core.Conflict, "usb_port_requirement")
		if out.Layout == nil || len(out.Layout.Connections) != 2 || out.Layout.Ports[3].Occupied {
			t.Fatalf("expected reported device layout and an unused Type-C: %+v", out.Layout)
		}
		in.PortNeeds[0].Free = false
		evaluate(t, in, core.Pass, "")
	})
}

func TestDisabledAndUnknownSpeed(t *testing.T) {
	in := Input{Complete: true,
		RearPorts: []Port{rear("slow", TypeC, 480), rear("usb4", TypeC, 40000)},
		Disabled:  []string{"usb4"},
		Devices:   []Device{{ID: "storage", USB: []USB{{Connector: TypeC, Modes: []int{10000, 40000}, MinMbps: 10000}}}},
	}
	evaluate(t, in, core.Conflict, "usb_devices")
	in.Complete = false
	in.RearPorts[0].Modes = nil
	evaluate(t, in, core.Unknown, "usb_devices")
	in.Disabled = nil
	out := evaluate(t, in, core.Pass, "")
	if out.Layout.Connections[0].PortID != "usb4" {
		t.Fatalf("unknown link incorrectly preferred: %+v", out.Layout)
	}
}

func TestPanelWithDisjointKnownModes(t *testing.T) {
	in := Input{Complete: true,
		Headers:     []Header{{ID: "type-e", Kind: "type-e", Modes: []int{5000}}},
		PanelCables: []PanelCable{{ID: "cable", HeaderKind: "type-e", Ports: []Port{rear("front-C", TypeC, 10000)}}},
		PortNeeds:   []PortNeed{{Connector: TypeC, Location: Front, Count: 1}},
	}
	out := evaluate(t, in, core.Conflict, "usb_port_requirement")
	if len(out.Layout.Ports) != 0 || !reflect.DeepEqual(out.Layout.UnconnectedPanels, []PanelWarning{{CableID: "cable", Cause: "usb_mode_unavailable"}}) {
		t.Fatalf("panel was counted despite incompatible modes: %+v", out.Layout)
	}
	in.PortNeeds = nil
	in.Devices = []Device{{ID: "camera", USB: []USB{{Connector: TypeC}}}}
	evaluate(t, in, core.Conflict, "usb_devices")
	in.Headers[0].Modes = nil
	in.Complete = false
	out = evaluate(t, in, core.Pass, "")
	if out.Layout.Connections[0].Mbps != 0 {
		t.Fatalf("shape-only assignment invented a link speed: %+v", out.Layout.Connections)
	}
}

func TestIdenticalPortsWithInsufficientCapacity(t *testing.T) {
	in := Input{Complete: true}
	for i := range 13 {
		in.RearPorts = append(in.RearPorts, rear(fmt.Sprintf("port-%02d", i), TypeA, 480))
		in.Devices = append(in.Devices, wired(fmt.Sprintf("device-%02d", i), 480))
	}
	in.Devices = append(in.Devices, wired("extra-device", 480))
	evaluate(t, in, core.Conflict, "usb_devices")
	in.Devices = in.Devices[:13]
	in.PortNeeds = []PortNeed{{Connector: TypeA, Free: true, Count: 1}}
	evaluate(t, in, core.Conflict, "usb_port_requirement")
}
