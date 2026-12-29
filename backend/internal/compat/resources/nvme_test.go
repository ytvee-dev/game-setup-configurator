package resources

import (
	"slices"
	"testing"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
)

func TestMatchNVMe(t *testing.T) {
	fourByFour := PCIeMode{Generation: 4, Lanes: 4}
	fourByTwo := PCIeMode{Generation: 4, Lanes: 2}
	fiveByTwo := PCIeMode{Generation: 5, Lanes: 2}
	for _, tc := range []struct {
		name       string
		slot       ModeList
		drive      ModeList
		wantStatus core.Status
		wantModes  []PCIeMode
		wantError  bool
	}{
		{"exact common pairs", ModeList{true, []PCIeMode{fiveByTwo, fourByFour, fourByTwo}}, ModeList{true, []PCIeMode{fourByFour, fourByTwo, fourByTwo}}, core.Pass, []PCIeMode{fourByTwo, fourByFour}, false},
		{"partial lists with evidence", ModeList{false, []PCIeMode{fourByTwo}}, ModeList{false, []PCIeMode{fourByFour, fourByTwo}}, core.Pass, []PCIeMode{fourByTwo}, false},
		{"full lists without intersection", ModeList{true, []PCIeMode{fiveByTwo}}, ModeList{true, []PCIeMode{fourByFour}}, core.Conflict, nil, false},
		{"partial list without intersection", ModeList{true, []PCIeMode{fiveByTwo}}, ModeList{false, []PCIeMode{fourByFour}}, core.Unknown, nil, false},
		{"invalid mode", ModeList{true, []PCIeMode{{Generation: 4}}}, ModeList{}, core.Unknown, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, inputs := range [][2]ModeList{{tc.slot, tc.drive}, {tc.drive, tc.slot}} {
				status, modes, err := MatchNVMe(inputs[0], inputs[1])
				if status != tc.wantStatus || !slices.Equal(modes, tc.wantModes) || (err != nil) != tc.wantError {
					t.Fatalf("got %s, %v, %v; want %s, %v (error %v)", status, modes, err, tc.wantStatus, tc.wantModes, tc.wantError)
				}
			}
		})
	}
}
