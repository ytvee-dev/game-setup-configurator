package storage

import (
	"reflect"
	"slices"
	"testing"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/resources"
)

var (
	gen4x2 = resources.PCIeMode{Generation: 4, Lanes: 2}
	gen4x4 = resources.PCIeMode{Generation: 4, Lanes: 4}
	gen5x2 = resources.PCIeMode{Generation: 5, Lanes: 2}
	gen5x4 = resources.PCIeMode{Generation: 5, Lanes: 4}
	nvme   = Connection{NVMe, "M"}
)

func drive(id, size string, modes ...resources.PCIeMode) Drive {
	return Drive{ID: id, Connection: nvme, Size: size, Modes: resources.ModeList{Complete: true, Modes: modes}}
}

func port(id string, drives []Drive, sizes []string, modes ...resources.PCIeMode) Port {
	clearance := make(map[string]core.Status, len(drives))
	for _, item := range drives {
		clearance[item.ID] = core.Pass
	}
	return Port{
		ID: id, Connections: []Connection{nvme}, ConnectionsComplete: true,
		Mounts: sizes, MountsComplete: true, Clearance: clearance,
		Modes: resources.ModeList{Complete: true, Modes: modes},
	}
}

func mustChoose(t *testing.T, input Input, want core.Status) Result {
	t.Helper()
	got, err := Choose(input)
	if err != nil || got.Status != want {
		t.Fatalf("Choose = %+v, %v; want %s", got, err, want)
	}
	return got
}

func TestT04_1And2MountAndInterface(t *testing.T) {
	ssd := drive("main", "2280", gen4x4)
	socket := port("m2", []Drive{ssd}, []string{"2280", "22110", "2260"}, gen4x4)
	input := Input{Drives: []Drive{ssd}, Variants: []Variant{{ID: "board", Ports: []Port{socket}}}, Complete: true}
	for _, size := range []string{"2280", "22110", "25110", "2242"} {
		t.Run(size, func(t *testing.T) {
			input.Drives[0].Size = size
			if size == "2280" || size == "22110" {
				mustChoose(t, input, core.Pass)
				return
			}
			got := mustChoose(t, input, core.Conflict)
			if got.Rejections[0].Rule != "35.2" {
				t.Fatalf("wrong rejection: %+v", got.Rejections)
			}
		})
	}
	input.Drives[0].Size = "2260"
	input.Drives[0].Connection = Connection{M2SATA, "B+M"}
	got := mustChoose(t, input, core.Conflict)
	if got.Rejections[0].Rule != "35.1" {
		t.Fatalf("wrong rejection: %+v", got.Rejections)
	}
	input.Drives[0].Connection = Connection{Interface: SATA25}
	input.Variants[0].Ports = []Port{{ID: "sata", Connections: []Connection{{Interface: SATA25}}, ConnectionsComplete: true}}
	got = mustChoose(t, input, core.Pass)
	if got.Layout.Assignments[0].Mode != (resources.PCIeMode{}) {
		t.Fatalf("unexpected PCIe mode for SATA: %+v", got)
	}
}

func TestT04_3And4PortPotentialAndLimit(t *testing.T) {
	ssd := drive("main", "2280", gen4x4)
	ports := []Port{
		port("a-gen4", []Drive{ssd}, []string{"2280"}, gen4x4),
		port("b-gen5", []Drive{ssd}, []string{"2280"}, gen5x4, gen4x4),
	}
	input := Input{Drives: []Drive{ssd}, PrimaryDrive: ssd.ID, Variants: []Variant{{ID: "board", Ports: ports}}, Complete: true}
	got := mustChoose(t, input, core.Pass)
	if got.Layout.Assignments[0].PortID != "a-gen4" || got.PrimaryPotential.PortID != "b-gen5" || got.PrimaryPotential.Mode != gen5x4 || !got.PrimaryPotential.Headroom {
		t.Fatalf("selected %+v, potential %+v", got.Layout, got.PrimaryPotential)
	}
	input.Drives[0].Modes.Modes = []resources.PCIeMode{gen4x4, gen5x4}
	input.Variants[0].Ports = ports[:1]
	got = mustChoose(t, input, core.Pass)
	if assignment := got.Layout.Assignments[0]; assignment.Mode != gen4x4 || !assignment.DriveLimited {
		t.Fatalf("wrong working mode or limit: %+v", assignment)
	}
	input.Drives[0].Modes.Modes = []resources.PCIeMode{gen5x4}
	mustChoose(t, input, core.Conflict)
	input.Drives[0].Modes.Complete = false
	mustChoose(t, input, core.Unknown)
}

func TestT04_5BandwidthAndManualAssignment(t *testing.T) {
	ssd := drive("main", "2280", gen4x2, gen4x4)
	input := Input{
		Drives: []Drive{ssd}, PrimaryDrive: ssd.ID, Complete: true,
		Variants: []Variant{
			{ID: "gen5", Disabled: []string{"extra"}, Ports: []Port{port("a", []Drive{ssd}, []string{"2280"}, gen5x2, gen4x2)}},
			{ID: "gen4", Ports: []Port{port("b", []Drive{ssd}, []string{"2280"}, gen4x4)}},
		},
	}
	got := mustChoose(t, input, core.Pass)
	if got.Layout.Assignments[0].Mode != gen4x4 {
		t.Fatalf("wrong working mode: %+v", got.Layout)
	}
	input.Drives[0].FixedPort = "a"
	got = mustChoose(t, input, core.Pass)
	if got.Layout.Assignments[0].Mode != gen4x2 || got.Alternative.Assignments[0].Mode != gen4x4 {
		t.Fatalf("selected %+v, alternative %+v", got.Layout, got.Alternative)
	}
	input.Drives[0].FixedPort = ""
	input.Drives[0].Modes.Modes = []resources.PCIeMode{gen4x2, gen4x4, gen5x2}
	got = mustChoose(t, input, core.Pass)
	if rate(gen5x2) != rate(gen4x4) || got.Layout.VariantID != "gen4" || got.PrimaryPotential.Headroom {
		t.Fatalf("equal throughput did not preserve the useful resource: %+v", got.Layout)
	}
}

func TestT04_6ReserveScarcePort(t *testing.T) {
	drives := []Drive{drive("main", "2280", gen4x4, gen4x2), drive("other", "22110", gen4x4)}
	ports := []Port{
		port("a-long", drives, []string{"22110", "2280"}, gen4x4),
		port("b-short", drives, []string{"2280"}, gen4x2),
	}
	input := Input{Drives: drives, PrimaryDrive: "main", Variants: []Variant{{ID: "board", Ports: ports}}, Complete: true}
	forward := mustChoose(t, input, core.Pass)
	if got := forward.Layout.Assignments; got[0].PortID != "b-short" || got[1].PortID != "a-long" || forward.PrimaryPotential.PortID != "b-short" {
		t.Fatalf("wrong joint assignment or potential: %+v, %+v", got, forward.PrimaryPotential)
	}
	slices.Reverse(drives)
	slices.Reverse(ports)
	reverse := mustChoose(t, input, core.Pass)
	if !reflect.DeepEqual(forward, reverse) {
		t.Fatalf("reversing inputs changed result: %+v vs %+v", forward, reverse)
	}
	input.Variants[0].OccupiedPorts = []string{"b-short"}
	got := mustChoose(t, input, core.Conflict)
	if !slices.ContainsFunc(got.Rejections, func(r Rejection) bool { return r.Cause == "port_occupied" && r.PortID == "b-short" }) {
		t.Fatalf("missing occupied port: %+v", got.Rejections)
	}
}

func TestT04_7RequiredUSB4(t *testing.T) {
	ssd := drive("main", "2280", gen4x4, gen4x2)
	input := Input{
		Drives: []Drive{ssd}, PrimaryDrive: ssd.ID, RequiredResources: []string{"usb4"}, Complete: true,
		Variants: []Variant{
			{ID: "full", Disabled: []string{"usb4"}, Ports: []Port{port("m2", []Drive{ssd}, []string{"2280"}, gen4x4)}},
			{ID: "shared", Ports: []Port{port("m2", []Drive{ssd}, []string{"2280"}, gen4x2)}},
		},
	}
	got := mustChoose(t, input, core.Pass)
	if assignment := got.Layout.Assignments[0]; assignment.Mode != gen4x2 || !assignment.DriveLimited {
		t.Fatalf("wrong working mode or limit: %+v", assignment)
	}
	input.Variants = input.Variants[:1]
	got = mustChoose(t, input, core.Conflict)
	if got.Rejections[0].ResourceID != "usb4" || got.Rejections[0].Cause != "required_resource_disabled" {
		t.Fatalf("missing disabled USB4: %+v", got.Rejections)
	}
	input.Complete = false
	mustChoose(t, input, core.Unknown)
}

func TestUnknownClearanceAndJointFeasibility(t *testing.T) {
	drives := []Drive{drive("a", "2280", gen4x4), drive("b", "2280", gen4x4)}
	a := port("a", drives, []string{"2280"}, gen4x4)
	b := port("b", drives, []string{"2280"}, gen4x4)
	delete(b.Clearance, "b")
	b.Clearance["a"] = core.Conflict
	input := Input{Drives: drives, Variants: []Variant{{ID: "board", Ports: []Port{a, b}}}, Complete: true}
	mustChoose(t, input, core.Unknown)
	input.Variants[0].Ports = []Port{b}
	mustChoose(t, input, core.Conflict)
}

func TestAssignmentFailureExplainsContentionAndPin(t *testing.T) {
	drives := []Drive{drive("a", "2280", gen4x4), drive("b", "2280", gen4x4)}
	socket := port("one", drives, []string{"2280"}, gen4x4)
	input := Input{Drives: drives, Variants: []Variant{{ID: "board", Ports: []Port{socket}}}, Complete: true}
	got := mustChoose(t, input, core.Conflict)
	if len(got.Rejections) != 1 || got.Rejections[0].Rule != "35.4" || got.Rejections[0].Cause != "no_joint_assignment" {
		t.Fatalf("missing joint assignment diagnostic: %+v", got.Rejections)
	}
	input.Drives = drives[:1]
	input.Drives[0].FixedPort = "other"
	got = mustChoose(t, input, core.Conflict)
	if got.Alternative.Assignments[0].PortID != "one" || got.Rejections[0].Cause != "manual_port_unavailable" {
		t.Fatalf("missing manual port diagnostic or alternative: %+v", got)
	}
}
