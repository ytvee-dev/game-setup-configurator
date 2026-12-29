package memory

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/platform"
)

type Family string

const (
	EXPO Family = "EXPO"
	XMP  Family = "XMP"
)

type Profile struct {
	Family Family
	MTs    uint
}

type Profiles struct {
	Values   []Profile
	Complete bool
}

type Population struct {
	DIMMsPerChannel uint
	Rank            string // Same documented layout key as platform.Layout.Rank.
}

type QVLEntry struct {
	Kit       string
	Modules   uint
	CPUSeries string
	Profile   Profile
}

// BoardOC applies to the selected board revision and applicable BIOS.
type BoardOC struct {
	Profiles  Profiles
	LimitsMTs map[Population]uint
	QVL       []QVLEntry
}

type Input struct {
	Layout          platform.Layout
	DIMMsPerChannel uint
	TargetMTs       uint // Minimum requested speed. Zero selects stock.
	Kit, CPUSeries  string
	OneKit          bool     // All installed modules belong to the same physical kit.
	KitOC           Profiles // Evidence for the entire installed memory population.
	Current         BoardOC  // Current or BIOS-independent evidence.
	ByBIOS          map[string]BoardOC
}

type Result struct {
	Launch       platform.Launch
	TargetStatus core.Status // Advisory. Launch.Check determines compatibility.
	OC           *Profile    // Present only when the target needs a confirmed OC profile.
	QVLMatch     bool
	Warning      string
	Limit        string
}

// Evaluate keeps platform launch authoritative and only evaluates OC after a
// stock mode is confirmed for the current hardware and firmware.
func Evaluate(input Input) (Result, error) {
	launch, err := platform.EvaluateLaunch(stockLayout(input))
	result := Result{Launch: launch, TargetStatus: launch.Check.Status}
	if err != nil || launch.Profile == nil {
		return result, err
	}
	if input.TargetMTs <= launch.Profile.MTs {
		return result, nil
	}

	board := input.Current
	if known, ok := input.ByBIOS[input.Layout.InstalledBIOS]; input.Layout.InstalledBIOS != "" && ok {
		board = known
	}
	population := Population{input.DIMMsPerChannel, input.Layout.Rank}
	limit := board.LimitsMTs[population]
	if limit != 0 && input.TargetMTs > limit {
		result.TargetStatus = core.Conflict
		result.Limit = fmt.Sprintf("Цель %d МТ/с превышает предел платы %d МТ/с для этой компоновки.", input.TargetMTs, limit)
		return result, nil
	}

	var selected Profile
	for _, profile := range input.KitOC.Values {
		if (profile.Family != EXPO && profile.Family != XMP) || profile.MTs < input.TargetMTs ||
			!slices.Contains(board.Profiles.Values, profile) {
			continue
		}
		if limit != 0 && profile.MTs > limit {
			continue
		}
		if selected.MTs == 0 || profile.MTs < selected.MTs ||
			(profile.MTs == selected.MTs && profile.Family < selected.Family) {
			selected = profile
		}
	}
	if selected.MTs != 0 {
		if limit == 0 {
			result.TargetStatus = core.Unknown
			result.Limit = "Предел разгона платы для этой компоновки не подтверждён."
			return result, nil
		}
		entry := QVLEntry{input.Kit, input.Layout.Modules, input.CPUSeries, selected}
		result.OC = &selected
		result.QVLMatch = input.OneKit && input.Kit != "" && input.CPUSeries != "" && slices.Contains(board.QVL, entry)
		result.Warning = fmt.Sprintf("Для %d МТ/с требуется включить %s в BIOS. Стабильность разгона не гарантируется.", selected.MTs, selected.Family)
		return result, nil
	}

	result.TargetStatus = core.Unknown
	if board.Profiles.Complete && input.KitOC.Complete {
		result.TargetStatus = core.Conflict
	}
	result.Limit = fmt.Sprintf("Общий профиль XMP или EXPO для скорости от %d МТ/с в пределах платы не подтверждён.", input.TargetMTs)
	return result, nil
}

func stockLayout(input Input) platform.Layout {
	layout := input.Layout
	// M04 uses Modules for both the SPD count and the key passed to 24.3.
	// Keep the total for SPD and supply the actual per-channel controller limit.
	rank, _, _ := strings.Cut(layout.Rank, "x")
	limit := layout.ControllerMTs[fmt.Sprintf("%dx%s", input.DIMMsPerChannel, rank)]
	layout.ControllerMTs = nil
	if input.DIMMsPerChannel > 0 && input.DIMMsPerChannel <= layout.Modules && rank != "" && limit > 0 {
		layout.ControllerMTs = map[string]uint{fmt.Sprintf("%dx%s", layout.Modules, rank): limit}
	}
	return layout
}
