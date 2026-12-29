package platform

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
)

type Profile struct {
	Code string
	MTs  uint
}

// FirmwareEvidence applies only to the corresponding BIOS. Current can also
// describe version-independent facts when the installed BIOS is unknown.
type FirmwareEvidence struct {
	StockMode     core.Status
	BoardProfiles []string
	CPUProfiles   []string
	ModuleSPD     [][]string
	Profiles      []Profile
	Complete      bool
	BoardMaxMTs   uint
}

type Layout struct {
	CPUID, BoardID               string
	MemoryIDs                    []string
	CPU, Revision, InstalledBIOS string
	CPUSupport                   []string
	SupportComplete              bool
	Releases                     []string     // manufacturer order, oldest to newest
	Fixed                        core.Results // 23.1, 24.1-2, 34.1-2 and 34.4-6 for this layout
	Modules                      uint
	Rank                         string // documented rank key, including any documented mixed layout
	ControllerMTs                map[string]uint
	Current                      FirmwareEvidence
	ByVersion                    map[string]FirmwareEvidence
}

type BIOSAction string

const (
	ConsultSeller  BIOSAction = "consult_seller"
	UpdateRequired BIOSAction = "update_required"
)

type BIOSNotice struct {
	Action   BIOSAction
	Version  string
	Message  string
	Question string
}

type Launch struct {
	Check      core.Check
	CPUSupport core.Status
	BIOS       core.Status
	Memory     core.Status
	Profile    *Profile
	Notice     *BIOSNotice
}

// EvaluateLaunch evaluates M05 for one layout. A notice includes a specific
// confirmed firmware and is never a successful result for the installed BIOS.
func EvaluateLaunch(layout Layout) (Launch, error) {
	result := Launch{
		Check:      core.Check{RuleID: "М05", Reason: "platform_launch", Required: true, Status: core.Unknown},
		CPUSupport: core.Unknown, BIOS: core.Unknown, Memory: core.Unknown,
	}
	for _, id := range append([]string{layout.CPUID, layout.BoardID}, layout.MemoryIDs...) {
		if id != "" {
			result.Check.PartIDs = append(result.Check.PartIDs, id)
		}
	}
	slices.Sort(result.Check.PartIDs)
	result.Check.PartIDs = slices.Compact(result.Check.PartIDs)
	if layout.CPUID == "" || layout.BoardID == "" {
		result.Check.Status = core.Pending
		return result, nil
	}
	if layout.CPU != "" && layout.CPUSupport != nil {
		windows, err := parseSupport(layout.CPUSupport)
		if err != nil {
			return result, err
		}
		ranks, err := releaseRanks(layout.Releases)
		if err != nil {
			return result, err
		}
		result.CPUSupport = revisionSupport(windows, layout.CPU, layout.Revision, layout.SupportComplete)
		result.BIOS, err = versionSupport(windows, layout.CPU, layout.Revision, layout.InstalledBIOS, ranks)
		if err != nil {
			return result, err
		}
		if result.BIOS == core.Conflict && !layout.SupportComplete {
			// A negative entry cannot rule out a missing, later support window.
			result.BIOS = core.Unknown
		}
		if len(layout.MemoryIDs) == 0 || slices.Contains(layout.MemoryIDs, "") {
			result.Check.Status = core.Pending
			return result, nil
		}
		return evaluateLayout(layout, result, windows, ranks)
	}
	if len(layout.MemoryIDs) == 0 || slices.Contains(layout.MemoryIDs, "") {
		result.Check.Status = core.Pending
	} else {
		result.Check.Status = combine(requiredLayoutStatus(layout.Fixed), core.Unknown)
	}
	return result, nil
}

func evaluateLayout(layout Layout, result Launch, windows []supportWindow, ranks map[string]int) (Launch, error) {
	fixed := requiredLayoutStatus(layout.Fixed)
	current := layout.Current
	if data, exists := layout.ByVersion[layout.InstalledBIOS]; layout.InstalledBIOS != "" && exists {
		current = data
	}
	result.Check.Status = combine(fixed, result.CPUSupport, result.BIOS, current.StockMode)
	if result.Check.Status != core.Conflict {
		memory, profile, err := bestProfile(layout, current)
		if err != nil {
			return result, err
		}
		result.Memory = memory
		result.Check.Status = combine(result.Check.Status, memory)
		if result.Check.Status == core.Pass {
			result.Profile = profile
		}
	}
	if fixed == core.Pass && result.CPUSupport == core.Pass &&
		(layout.InstalledBIOS != "" || result.Check.Status != core.Conflict) {
		notice, err := firmwareNotice(layout, result.BIOS, windows, ranks)
		if err != nil {
			return result, err
		}
		result.Notice = notice
	}
	return result, nil
}

func requiredLayoutStatus(results core.Results) core.Status {
	status := core.Pass
	for _, id := range []string{"23.1", "24.1", "24.2", "34.1", "34.2", "34.4", "34.5", "34.6"} {
		check := results.Lookup(id)
		if id == "34.4" && check == core.NotApplicable {
			continue
		}
		status = combine(status, check)
	}
	return status
}

// For M05 only an explicitly satisfied prerequisite establishes launch.
func combine(checks ...core.Status) core.Status {
	status := core.Pass
	for _, check := range checks {
		switch check {
		case core.Conflict:
			return core.Conflict
		case core.Pass:
		case core.Pending:
			if status == core.Pass {
				status = core.Pending
			}
		default:
			status = core.Unknown
		}
	}
	return status
}

func bestProfile(layout Layout, data FirmwareEvidence) (core.Status, *Profile, error) {
	spd := spdStatus(data.BoardProfiles, data.ModuleSPD, data.CPUProfiles, float64(layout.Modules), data.Complete)
	if spd != core.Pass {
		return spd, nil, nil
	}

	profiles := slices.Clone(data.Profiles)
	slices.SortFunc(profiles, func(a, b Profile) int {
		if a.MTs > b.MTs {
			return -1
		}
		if a.MTs < b.MTs {
			return 1
		}
		return strings.Compare(a.Code, b.Code)
	})
	unknown := false
	tested := make(map[string]struct{}, len(profiles))
	for _, profile := range profiles {
		if _, duplicate := tested[profile.Code]; profile.Code == "" || duplicate {
			return core.Unknown, nil, fmt.Errorf("empty or duplicate SPD profile %q", profile.Code)
		}
		tested[profile.Code] = struct{}{}
	}
	clear(tested)
	for _, profile := range profiles {
		if !slices.Contains(data.BoardProfiles, profile.Code) || !slices.Contains(data.CPUProfiles, profile.Code) ||
			slices.ContainsFunc(data.ModuleSPD, func(module []string) bool { return !slices.Contains(module, profile.Code) }) {
			continue
		}
		tested[profile.Code] = struct{}{}
		if profile.MTs == 0 || data.BoardMaxMTs == 0 || layout.Rank == "" {
			unknown = true
			continue
		}
		status, _, err := Evaluate("24.3", core.Applicable, true, layout.ControllerMTs, layout.Modules, layout.Rank, profile.MTs, data.BoardMaxMTs)
		if err != nil {
			return core.Unknown, nil, err
		}
		if status == core.Pass {
			return core.Pass, &profile, nil
		}
		unknown = unknown || status != core.Conflict
	}
	if unknown || !data.Complete {
		return core.Unknown, nil, nil
	}
	// A shared SPD signature with absent timing metadata is still unknown.
	for _, code := range data.BoardProfiles {
		if slices.Contains(data.CPUProfiles, code) && !slices.ContainsFunc(data.ModuleSPD, func(module []string) bool { return !slices.Contains(module, code) }) {
			if _, exists := tested[code]; !exists {
				return core.Unknown, nil, nil
			}
		}
	}
	return core.Conflict, nil, nil
}

func firmwareNotice(layout Layout, bios core.Status, windows []supportWindow, ranks map[string]int) (*BIOSNotice, error) {
	unknown := layout.InstalledBIOS == "" && bios == core.Unknown
	outdated := layout.InstalledBIOS != "" && bios == core.Conflict
	if !unknown && !outdated {
		return nil, nil
	}
	candidates := slices.Clone(layout.Releases)
	if unknown {
		// A published first supported version proves support even if the release
		// sequence is unavailable. The known-installed case needs proven order.
		for _, window := range windows {
			if window.cpu == layout.CPU && (window.revision == layout.Revision || window.revision == "all") &&
				window.start != "all" && !slices.Contains(candidates, window.start) {
				candidates = append(candidates, window.start)
			}
		}
	}
	for _, version := range candidates {
		if unknown && !slices.ContainsFunc(windows, func(window supportWindow) bool {
			return window.cpu == layout.CPU && (window.revision == layout.Revision || window.revision == "all") &&
				window.start != "all" && window.contains(version, ranks) == core.Pass
		}) {
			continue
		}
		if outdated {
			current, known := ranks[layout.InstalledBIOS]
			if !known || ranks[version] <= current {
				continue
			}
		}
		status, err := versionSupport(windows, layout.CPU, layout.Revision, version, ranks)
		if err != nil {
			return nil, err
		}
		data, exists := layout.ByVersion[version]
		if status != core.Pass || !exists || data.StockMode != core.Pass {
			continue
		}
		memory, _, err := bestProfile(layout, data)
		if err != nil {
			return nil, err
		}
		if memory != core.Pass {
			continue
		}
		if unknown {
			return &BIOSNotice{
				Action: ConsultSeller, Version: version,
				Message:  fmt.Sprintf("Требуется консультация. Поддержка подтверждена для BIOS %s. Может понадобиться обновление.", version),
				Question: fmt.Sprintf("Какая версия BIOS установлена на этой плате? Подтверждена ли версия %s?", version),
			}, nil
		}
		return &BIOSNotice{Action: UpdateRequired, Version: version, Message: fmt.Sprintf("Для запуска требуется обновление BIOS до подтверждённой версии %s.", version)}, nil
	}
	return nil, nil
}
