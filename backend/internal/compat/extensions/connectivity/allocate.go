package connectivity

import (
	"slices"
	"strconv"
)

type receiverUse struct {
	portID string
	count  int
	mbps   int
}

func assignDevices(in Input, ports []PortState, bluetooth bool, needs []PortNeed) ([]Connection, bool) {
	devices := ordered(in.Devices, func(d Device) string { return d.ID })
	receivers := make(map[string]Receiver, len(in.Receivers))
	receiverOrder := ordered(in.Receivers, func(r Receiver) string { return r.ID })
	for _, receiver := range receiverOrder {
		receivers[receiver.ID] = receiver
	}
	active := make(map[string]receiverUse)
	chosen := make([]Connection, len(devices))
	mandatoryUSB := make([]int, len(devices)+1)
	for i := len(devices) - 1; i >= 0; i-- {
		device := devices[i]
		mandatoryUSB[i] = mandatoryUSB[i+1]
		mayShareReceiver := slices.ContainsFunc(device.ReceiverIDs, func(id string) bool { return receivers[id].Capacity > 0 })
		if !(device.Bluetooth && bluetooth) && !mayShareReceiver {
			mandatoryUSB[i]++
		}
	}
	visited := make([]map[string]bool, len(devices))

	var visit func(int) bool
	visit = func(index int) bool {
		if !meetsNeeds(needs, ports) {
			return false
		}
		if index == len(devices) {
			return true
		}
		key := make([]byte, 0, len(ports)+2*len(receiverOrder))
		free := 0
		for _, port := range ports {
			if port.Occupied {
				key = append(key, '1')
			} else {
				free++
				key = append(key, '0')
			}
		}
		if free < mandatoryUSB[index] {
			return false
		}
		for _, receiver := range receiverOrder {
			key = strconv.AppendInt(append(key, ':'), int64(active[receiver.ID].count), 10)
		}
		// Feasibility of remaining devices depends on occupancy and receiver capacity.
		// The order in which earlier devices obtained those resources is irrelevant.
		state := string(key)
		if visited[index][state] {
			return false
		}
		if visited[index] == nil {
			visited[index] = make(map[string]bool)
		}
		visited[index][state] = true
		device := devices[index]
		if device.Bluetooth && bluetooth {
			chosen[index] = Connection{DeviceID: device.ID, Bluetooth: true}
			if visit(index + 1) {
				return true
			}
		}

		for _, id := range device.ReceiverIDs {
			receiver := receivers[id]
			use := active[id]
			if use.count >= receiver.Capacity {
				continue
			}
			if use.count != 0 {
				chosen[index] = Connection{DeviceID: device.ID, PortID: use.portID, ReceiverID: id, Mbps: use.mbps}
				active[id] = receiverUse{use.portID, use.count + 1, use.mbps}
				if visit(index + 1) {
					return true
				}
				active[id] = use
				continue
			}
			for i := range ports {
				speed, ok := matchUSB(receiver.USB, ports[i])
				if !ok {
					continue
				}
				ports[i].Occupied = true
				active[id] = receiverUse{ports[i].ID, 1, speed}
				chosen[index] = Connection{DeviceID: device.ID, PortID: ports[i].ID, ReceiverID: id, Mbps: speed}
				if visit(index + 1) {
					return true
				}
				ports[i].Occupied = false
				delete(active, id)
			}
		}

		for _, need := range device.USB {
			for i := range ports {
				speed, ok := matchUSB(need, ports[i])
				if !ok {
					continue
				}
				chosen[index] = Connection{DeviceID: device.ID, PortID: ports[i].ID, Mbps: speed}
				ports[i].Occupied = true
				if visit(index + 1) {
					return true
				}
				ports[i].Occupied = false
			}
		}
		return false
	}
	if visit(0) {
		return chosen, true
	}
	return nil, false
}

func matchUSB(need USB, port PortState) (int, bool) {
	if port.Occupied || !matchesPort(port.Port, need.Connector, need.Location) {
		return 0, false
	}
	speed := 0
	for _, mode := range port.Modes {
		if slices.Contains(need.Modes, mode) {
			speed = max(speed, mode)
		}
	}
	// A documented shape suffices for a shape-only requirement.
	knownNoCommonMode := len(need.Modes) != 0 && len(port.Modes) != 0 && speed == 0
	return speed, !knownNoCommonMode && speed >= need.MinMbps
}

func matchesPort(port Port, connector Connector, location Location) bool {
	return port.Connector == connector && (location == "" || port.Location == location)
}

func meetsNeeds(needs []PortNeed, ports []PortState) bool {
	for _, need := range needs {
		count := 0
		for _, port := range ports {
			if matchesPort(port.Port, need.Connector, need.Location) && (!need.Free || !port.Occupied) &&
				(need.MinMbps == 0 || slices.ContainsFunc(port.Modes, func(mode int) bool { return mode >= need.MinMbps })) {
				count++
			}
		}
		if count < need.Count {
			return false
		}
	}
	return true
}
