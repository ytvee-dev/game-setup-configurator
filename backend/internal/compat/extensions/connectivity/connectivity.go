// Package connectivity evaluates Wi-Fi and USB in one confirmed hardware layout.
package connectivity

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/resources"
)

const maxSafeKZT = 1<<53 - 1

var impossible = []core.Check{{Required: true, Status: core.Conflict}}
var feasible = []core.Check{{Required: true, Status: core.Pass}}

// Evaluate expects one active resource layout, with stable physical IDs.
// Complete describes the evidence needed to prove that no solution exists.
func Evaluate(input Input) (Result, error) {
	out := Result{BoardRadio: input.BoardRadio}
	if err := validate(input); err != nil {
		out.Status = core.Unknown
		return out, err
	}
	groups := panelGroups(input)
	var fallback *Layout
	pathAvailable := false
	for _, path := range wifiPaths(input) {
		fixed := resources.Group{ID: "fixed", Complete: true, Options: []resources.Option{{
			ID: "fixed", Takes: append(slices.Clone(input.Reserved), path.resources...), Disables: input.Disabled,
		}}}
		var best Layout
		search, err := resources.Search(append(groups, fixed), nil, func(candidate resources.Layout) ([]core.Check, error) {
			layout := makeLayout(input, path, candidate)
			if allocate(input, path, &layout, &pathAvailable, &fallback) {
				if best.Ports == nil || len(layout.UnconnectedPanels) < len(best.UnconnectedPanels) {
					best = layout
				}
				return feasible, nil
			}
			return impossible, nil
		})
		if err != nil {
			out.Status = core.Unknown
			return out, err
		}
		if search.Layout != nil {
			out.Status, out.Layout = core.Pass, &best
			return out, nil
		}
	}

	out.Status, out.Cause = core.Conflict, "usb_devices"
	switch {
	case fallback != nil:
		out.Cause, out.Layout = "usb_port_requirement", fallback
	case !pathAvailable && input.WiFi.Required:
		out.Cause = "wifi_requirement"
	}
	if input.Pending {
		out.Status = core.Pending
	} else if !input.Complete {
		out.Status = core.Unknown
	}
	return out, nil
}

func allocate(in Input, path wifiPath, layout *Layout, pathAvailable *bool, fallback **Layout) bool {
	try := func() bool {
		*pathAvailable = true
		connections, ok := assignDevices(in, layout.Ports, layout.Bluetooth, in.PortNeeds)
		if !ok {
			if *fallback == nil && len(in.PortNeeds) != 0 {
				copy := *layout
				copy.Ports = slices.Clone(layout.Ports)
				if connected, found := assignDevices(in, copy.Ports, copy.Bluetooth, nil); found {
					copy.Connections = connected
					addPortClaims(&copy)
					*fallback = &copy
				}
			}
			return false
		}
		layout.Connections = connections
		addPortClaims(layout)
		return true
	}
	if path.adapter == nil || path.adapter.USB == nil {
		return try()
	}
	for i := range layout.Ports {
		speed, ok := matchUSB(*path.adapter.USB, layout.Ports[i])
		if !ok {
			continue
		}
		layout.AdapterPortID, layout.AdapterMbps = layout.Ports[i].ID, speed
		layout.Ports[i].Occupied = true
		if try() {
			return true
		}
		layout.Ports[i].Occupied = false
	}
	return false
}

func addPortClaims(layout *Layout) {
	for _, port := range layout.Ports {
		if port.Occupied {
			layout.Resources = append(layout.Resources, port.ID)
		}
	}
	slices.Sort(layout.Resources)
	layout.Resources = slices.Compact(layout.Resources)
}

func panelGroups(in Input) []resources.Group {
	groups := make([]resources.Group, 0, len(in.PanelCables)+1)
	for _, cable := range in.PanelCables {
		group := resources.Group{ID: "panel:" + cable.ID, Complete: in.Complete, Optional: true}
		for _, header := range in.Headers {
			if header.Kind == cable.HeaderKind && len(panelPorts(cable, header)) > 0 {
				group.Options = append(group.Options, resources.Option{ID: header.ID, Takes: []string{header.ID}})
			}
		}
		groups = append(groups, group)
	}
	return groups
}

func makeLayout(in Input, path wifiPath, candidate resources.Layout) Layout {
	layout := Layout{BuiltinWiFi: path.builtin, Bluetooth: path.bluetooth, AddedPriceKZT: path.price,
		Resources: slices.Clone(candidate.Occupied), Ports: make([]PortState, 0, len(in.RearPorts))}
	if path.adapter != nil {
		layout.AdapterID = path.adapter.ID
	}
	if in.BudgetRemainingKZT != nil {
		extra := max(0, path.price-*in.BudgetRemainingKZT)
		layout.OverBudgetKZT = &extra
	}

	addPort := func(port Port, location Location) {
		if slices.Contains(candidate.Disabled, port.ID) {
			return
		}
		port.Location = location
		layout.Ports = append(layout.Ports, PortState{Port: port, Occupied: slices.Contains(candidate.Occupied, port.ID)})
	}
	for _, port := range in.RearPorts {
		addPort(port, Rear)
	}
	for _, cable := range ordered(in.PanelCables, func(c PanelCable) string { return c.ID }) {
		id, connected := candidate.Assignments["panel:"+cable.ID]
		if !connected {
			cause := "header_unavailable"
			if !in.Complete {
				cause = "header_unconfirmed"
			} else if slices.ContainsFunc(in.Headers, func(header Header) bool {
				return header.Kind == cable.HeaderKind && len(panelPorts(cable, header)) == 0 &&
					!slices.Contains(candidate.Occupied, header.ID) && !slices.Contains(candidate.Disabled, header.ID)
			}) {
				cause = "usb_mode_unavailable"
			}
			layout.UnconnectedPanels = append(layout.UnconnectedPanels, PanelWarning{CableID: cable.ID, Cause: cause})
			continue
		}
		header := in.Headers[slices.IndexFunc(in.Headers, func(h Header) bool { return h.ID == id })]
		ports := panelPorts(cable, header)
		if len(ports) < len(cable.Ports) {
			layout.UnconnectedPanels = append(layout.UnconnectedPanels, PanelWarning{CableID: cable.ID, Cause: "usb_mode_unavailable"})
		}
		for _, port := range ports {
			addPort(port, Front)
		}
	}
	slices.SortFunc(layout.Ports, func(a, b PortState) int { return strings.Compare(a.ID, b.ID) })
	return layout
}

func panelPorts(cable PanelCable, header Header) []Port {
	ports := make([]Port, 0, len(cable.Ports))
	for _, port := range cable.Ports {
		var common []int
		for _, mode := range port.Modes {
			if slices.Contains(header.Modes, mode) {
				common = append(common, mode)
			}
		}
		if len(common) == 0 && len(header.Modes) != 0 && len(port.Modes) != 0 {
			continue
		}
		port.Modes = common
		ports = append(ports, port)
	}
	return ports
}

func ordered[T any](items []T, id func(T) string) []T {
	out := slices.Clone(items)
	slices.SortFunc(out, func(a, b T) int { return strings.Compare(id(a), id(b)) })
	return out
}

func validate(in Input) error {
	physical := make(map[string]bool)
	check := func(ids map[string]bool, id string) error {
		if strings.TrimSpace(id) == "" || ids[id] {
			return fmt.Errorf("empty or duplicate connectivity ID %q", id)
		}
		ids[id] = true
		return nil
	}

	for _, port := range in.RearPorts {
		if err := check(physical, port.ID); err != nil {
			return err
		}
	}
	for _, header := range in.Headers {
		if err := check(physical, header.ID); err != nil {
			return err
		}
	}
	panels := make(map[string]bool)
	for _, cable := range in.PanelCables {
		if err := check(panels, cable.ID); err != nil {
			return err
		}
		for _, port := range cable.Ports {
			if err := check(physical, port.ID); err != nil {
				return err
			}
		}
	}
	devices := make(map[string]bool)
	for _, device := range in.Devices {
		if err := check(devices, device.ID); err != nil {
			return err
		}
	}
	receivers := make(map[string]bool)
	for _, receiver := range in.Receivers {
		if err := check(receivers, receiver.ID); err != nil {
			return err
		}
	}
	adapters := make(map[string]bool)
	for _, adapter := range in.Adapters {
		if err := check(adapters, adapter.ID); err != nil {
			return err
		}
		if adapter.PriceKZT != nil && (*adapter.PriceKZT < 0 || *adapter.PriceKZT > maxSafeKZT) {
			return fmt.Errorf("adapter %q price outside the KZT range", adapter.ID)
		}
		for _, slot := range adapter.Slots {
			if physical[slot] || strings.TrimSpace(slot) == "" {
				return fmt.Errorf("invalid PCIe slot ID %q", slot)
			}
		}
	}
	if budget := in.BudgetRemainingKZT; budget != nil && (*budget > maxSafeKZT || *budget < -maxSafeKZT) {
		return fmt.Errorf("remaining budget outside the KZT range")
	}
	return nil
}
