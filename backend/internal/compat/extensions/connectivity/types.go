package connectivity

import "github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"

type Connector string

const (
	TypeA Connector = "type_a"
	TypeC Connector = "type_c"
)

type Location string

const (
	Rear  Location = "rear"
	Front Location = "front"
)

// Modes are exact, documented link rates in Mbps, including supported fallback modes.
type Port struct {
	ID        string
	Connector Connector
	Location  Location
	Modes     []int
}

type Header struct {
	ID    string
	Kind  string
	Modes []int
}

// PanelCable connects all its ports through a single header. Port modes already
// account for the panel and cable.
type PanelCable struct {
	ID         string
	HeaderKind string
	Ports      []Port
}

type USB struct {
	Connector Connector
	Location  Location
	Modes     []int
	MinMbps   int
}

type Device struct {
	ID          string
	USB         []USB
	ReceiverIDs []string
	Bluetooth   bool
}

type Receiver struct {
	ID       string
	USB      USB
	Capacity int
}

type PortNeed struct {
	Connector Connector
	Location  Location
	MinMbps   int
	Count     int
	Free      bool
}

type WiFiVersion uint8

const (
	WiFi4 WiFiVersion = iota + 1
	WiFi5
	WiFi6
	WiFi6E
	WiFi7
)

type WiFiNeed struct {
	// Required is false both for an unanswered question and for an explicit opt-out.
	Required    bool
	BuiltinOnly bool
	Minimum     WiFiVersion
	BandsMHz    []int
}

type Radio struct {
	Version   WiFiVersion
	BandsMHz  []int
	Bluetooth bool
}

type Adapter struct {
	ID    string
	Radio Radio
	USB   *USB
	// Slots contain only confirmed active, accessible PCIe placements.
	Slots []string
	// A nonempty kind denotes a separate header required only for Bluetooth.
	BluetoothHeaderKind string
	// Existing adapters are already included in the caller's subtotal.
	Existing bool
	PriceKZT *int64
}

type Input struct {
	BoardRadio  *Radio
	WiFi        WiFiNeed
	Adapters    []Adapter
	RearPorts   []Port
	Headers     []Header
	PanelCables []PanelCable
	Devices     []Device
	Receivers   []Receiver
	PortNeeds   []PortNeed
	// Reserved and Disabled use the same physical IDs as ports, headers and slots.
	Reserved []string
	Disabled []string
	Complete bool
	Pending  bool
	// BudgetRemainingKZT is the signed budget less the complete current subtotal.
	BudgetRemainingKZT *int64
}

type Connection struct {
	DeviceID   string
	PortID     string
	ReceiverID string
	Bluetooth  bool
	Mbps       int
}

type PortState struct {
	Port
	Occupied bool
}

type PanelWarning struct {
	CableID string
	Cause   string
}

type Layout struct {
	AdapterID         string
	AdapterPortID     string
	AdapterMbps       int
	BuiltinWiFi       bool
	Bluetooth         bool
	Resources         []string
	Connections       []Connection
	Ports             []PortState
	UnconnectedPanels []PanelWarning
	AddedPriceKZT     int64
	OverBudgetKZT     *int64
}

type Result struct {
	Status core.Status
	// Cause describes the single principal deficit.
	Cause      string
	BoardRadio *Radio
	Layout     *Layout
}
