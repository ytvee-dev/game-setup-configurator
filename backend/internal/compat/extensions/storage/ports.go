package storage

import (
	"fmt"
	"slices"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/resources"
)

type Interface string

const (
	NVMe   Interface = "m2_nvme"
	M2SATA Interface = "m2_sata"
	SATA25 Interface = "sata_25"
)

// Connection describes a documented interface and, for M.2, a compatible drive key.
type Connection struct {
	Interface Interface
	Key       string
}

type Drive struct {
	ID         string
	Connection Connection
	Size       string
	Modes      resources.ModeList
	// FixedPort is the manually selected physical port, if any.
	FixedPort string
}

type Port struct {
	ID                  string
	Connections         []Connection
	ConnectionsComplete bool
	Mounts              []string
	MountsComplete      bool
	Modes               resources.ModeList
	// Clearance maps drive IDs to the result of the heatsink and spacing check 35.5.
	Clearance map[string]core.Status
}

type Assignment struct {
	DriveID      string
	PortID       string
	Mode         resources.PCIeMode
	DriveLimited bool
}

type portMatch struct {
	status     core.Status
	rule       string
	assignment Assignment
	peak       resources.PCIeMode
}

func matchPort(drive Drive, port Port) (portMatch, error) {
	out := portMatch{status: core.Pass, assignment: Assignment{DriveID: drive.ID, PortID: port.ID}}
	apply := func(status core.Status, rule string) {
		if out.status != core.Conflict && (status == core.Conflict || (status == core.Unknown && out.status == core.Pass)) {
			out.status, out.rule = status, rule
		}
	}
	knownInterface := drive.Connection.Interface == NVMe || drive.Connection.Interface == M2SATA || drive.Connection.Interface == SATA25
	knownKey := drive.Connection.Interface == SATA25 || drive.Connection.Key != ""
	if !knownInterface || !knownKey {
		apply(core.Unknown, "35.1")
	} else {
		apply(matchFact(slices.Contains(port.Connections, drive.Connection), port.ConnectionsComplete), "35.1")
	}
	if drive.Connection.Interface == NVMe || drive.Connection.Interface == M2SATA {
		apply(matchFact(drive.Size != "" && slices.Contains(port.Mounts, drive.Size), drive.Size != "" && port.MountsComplete), "35.2")
		switch port.Clearance[drive.ID] {
		case core.Pass:
		case core.Conflict:
			apply(core.Conflict, "35.5")
		default:
			apply(core.Unknown, "35.5")
		}
	}
	if drive.Connection.Interface != NVMe || out.status == core.Conflict {
		return out, nil
	}

	status, common, err := resources.MatchNVMe(port.Modes, drive.Modes)
	if err != nil {
		return out, err
	}
	apply(status, "35.3")
	if out.status != core.Pass {
		return out, nil
	}
	for _, modes := range [][]resources.PCIeMode{port.Modes.Modes, drive.Modes.Modes} {
		for _, mode := range modes {
			if mode.Generation > 5 || mode.Lanes > 16 {
				return out, fmt.Errorf("PCIe mode outside the supported range: %+v", mode)
			}
		}
	}
	out.peak = fastest(port.Modes.Modes)
	out.assignment.Mode = fastest(common)
	out.assignment.DriveLimited = rate(out.assignment.Mode) < rate(fastest(drive.Modes.Modes))
	return out, nil
}

func matchFact(found, complete bool) core.Status {
	if found {
		return core.Pass
	}
	if complete {
		return core.Conflict
	}
	return core.Unknown
}

// rate compares encoded throughput with a shared denominator. Gen1 and Gen2
// use 8b/10b, and Gen3 through Gen5 use 128b/130b.
func rate(mode resources.PCIeMode) int {
	return [...]int{0, 2600, 5200, 10240, 20480, 40960}[mode.Generation] * mode.Lanes
}

func fastest(modes []resources.PCIeMode) resources.PCIeMode {
	var best resources.PCIeMode
	for _, mode := range modes {
		if rate(mode) > rate(best) || (rate(mode) == rate(best) && mode.Generation > best.Generation) {
			best = mode
		}
	}
	return best
}
