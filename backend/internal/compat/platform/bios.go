package platform

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
)

type supportWindow struct {
	cpu, revision, start, stop string
}

func parseSupport(rows []string) ([]supportWindow, error) {
	windows := make([]supportWindow, 0, len(rows))
	for _, row := range rows {
		fields := strings.Split(row, "/")
		if (len(fields) != 3 && len(fields) != 4) || slices.Contains(fields, "") {
			return nil, fmt.Errorf("invalid CPU support entry %q", row)
		}
		window := supportWindow{cpu: fields[0], revision: fields[1], start: fields[2]}
		if len(fields) == 4 {
			window.stop = fields[3]
			if window.stop == "all" || window.stop == window.start {
				return nil, fmt.Errorf("invalid BIOS interval in %q", row)
			}
		}
		windows = append(windows, window)
	}
	return windows, nil
}

func boardSupport(a arguments) (core.Status, error) {
	windows, err := parseSupport(a.ss(1))
	if err != nil {
		return core.Unknown, err
	}
	return revisionSupport(windows, a.s(0), a.s(2), a.b(3)), nil
}

func revisionSupport(windows []supportWindow, cpu, revision string, complete bool) core.Status {
	unknownRevision := false
	for _, window := range windows {
		if window.cpu != cpu {
			continue
		}
		if window.revision == "all" || window.revision == revision {
			return core.Pass
		}
		unknownRevision = unknownRevision || revision == ""
	}
	if complete && !unknownRevision {
		return core.Conflict
	}
	return core.Unknown
}

func biosSupport(a arguments) (core.Status, error) {
	windows, err := parseSupport(a.ss(1))
	if err != nil {
		return core.Unknown, err
	}
	releases, err := releaseRanks(a.ss(4))
	if err != nil {
		return core.Unknown, err
	}
	return versionSupport(windows, a.s(0), a.s(2), a.s(3), releases)
}

func releaseRanks(releases []string) (map[string]int, error) {
	ranks := make(map[string]int, len(releases))
	for i, version := range releases {
		if _, duplicate := ranks[version]; duplicate || version == "all" || strings.TrimSpace(version) == "" {
			return nil, fmt.Errorf("invalid or duplicate BIOS release %q", version)
		}
		ranks[version] = i
	}
	return ranks, nil
}

func versionSupport(windows []supportWindow, cpu, revision, version string, ranks map[string]int) (core.Status, error) {
	status := core.Conflict
	matched := false
	for _, window := range windows {
		if window.cpu != cpu || (window.revision != "all" && window.revision != revision) {
			continue
		}
		matched = true
		start, hasStart := ranks[window.start]
		stop, hasStop := ranks[window.stop]
		if hasStart && hasStop && start >= stop {
			return core.Unknown, fmt.Errorf("BIOS interval %q to %q contradicts release order", window.start, window.stop)
		}
		switch window.contains(version, ranks) {
		case core.Pass:
			status = core.Pass
		case core.Unknown:
			if status != core.Pass {
				status = core.Unknown
			}
		}
	}
	if !matched {
		return core.Unknown, nil
	}
	return status, nil
}

func (window supportWindow) contains(version string, ranks map[string]int) core.Status {
	if window.start == "all" && window.stop == "" {
		return core.Pass
	}
	if version == "" {
		return core.Unknown
	}
	if version == window.stop {
		return core.Conflict
	}
	if version == window.start {
		return core.Pass
	}
	rank, known := ranks[version]
	if !known {
		return core.Unknown
	}
	start, hasStart := ranks[window.start]
	stop, hasStop := ranks[window.stop]
	if (hasStart && rank < start) || (hasStop && rank >= stop) {
		return core.Conflict
	}
	if (window.start != "all" && !hasStart) || (window.stop != "" && !hasStop) {
		return core.Unknown
	}
	return core.Pass
}
