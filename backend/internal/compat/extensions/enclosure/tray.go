package enclosure

import (
	"fmt"
	"slices"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
)

type ConnectorLayout string

const (
	Standard    ConnectorLayout = "standard"
	BackConnect ConnectorLayout = "back_connect"
)

type ModelRevision struct {
	Model    string
	Revision string
}

type Motherboard struct {
	ID       string
	Admitted bool
	ModelRevision
	Format          string
	Layout          ConnectorLayout
	RequiredCutouts []string // Complete list of documented positions for this exact revision.
}

type Tray struct {
	StandardSupport core.Status // Pass or Conflict when documented.
	BackSupport     core.Status // Pass confirms the layout; matching positions still need proof.
	ExactBoards     map[ModelRevision]core.Status
	Cutouts         []string
	CutoutsComplete bool
}

type Case struct {
	ID       string
	Name     string
	Admitted bool
	Trays    map[string]Tray // Keyed by motherboard form factor.
}

type Fit struct {
	Check          core.Check
	RequiredFormat string
	RequiredLayout ConnectorLayout
	MissingCutouts []string
	Replacement    string
	SellerQuestion string
}

// EvaluateFit takes the current pair in canonical order regardless of which
// part was selected first. Geometry contains the results of 03.1 and 03.3.
// Mark 03.3 not applicable when the case has no width limit for this format.
func EvaluateFit(enclosure Case, board Motherboard, geometry core.Results) Fit {
	result := Fit{
		Check: core.Check{
			RuleID: "MVP-01", Required: true, Reason: "board_tray_layout", Status: core.Unknown,
		},
		RequiredFormat: board.Format, RequiredLayout: board.Layout,
	}
	for _, id := range []string{enclosure.ID, board.ID} {
		if id != "" {
			result.Check.PartIDs = append(result.Check.PartIDs, id)
		}
	}
	if len(result.Check.PartIDs) < 2 {
		result.Check.Status = core.Pending
		return result
	}
	format, width := geometry.Lookup("03.1"), geometry.Lookup("03.3")
	if format == core.Conflict || width == core.Conflict {
		// The base check already explains why the pair cannot be installed.
		result.Check.Status = core.NotApplicable
		return result
	}
	if format != core.Pass || (width != core.Pass && width != core.NotApplicable) || board.Format == "" {
		return result
	}

	tray := enclosure.Trays[board.Format]
	switch board.Layout {
	case Standard:
		switch tray.StandardSupport {
		case core.Pass:
			result.Check.Status = core.NotApplicable
		case core.Conflict:
			result.Check.Status = core.Conflict
		}
	case BackConnect:
		result.Check.Status, result.MissingCutouts = backFit(tray, board)
	default:
		// Missing layout evidence is unknown. An invalid layout is not a request for advice.
		if board.Layout != "" {
			return result
		}
	}

	switch result.Check.Status {
	case core.Conflict:
		result.Replacement = "Выберите совместимый корпус или другую материнскую плату."
	case core.Unknown:
		if enclosure.Admitted && board.Admitted {
			caseName := enclosure.Name
			if caseName == "" {
				caseName = enclosure.ID
			}
			boardName := board.Model
			if boardName == "" {
				boardName = board.ID
			}
			if board.Revision != "" {
				boardName += " (ревизия " + board.Revision + ")"
			}
			result.SellerQuestion = fmt.Sprintf("Подходит ли поддон корпуса %s для платы %s формата %s?", caseName, boardName, board.Format)
			if board.Layout == BackConnect {
				result.SellerQuestion += " Есть ли вырезы под все её задние разъёмы?"
			}
		}
	}
	return result
}

func backFit(tray Tray, board Motherboard) (core.Status, []string) {
	if board.Model != "" && board.Revision != "" {
		exact := tray.ExactBoards[board.ModelRevision]
		if exact == core.Pass || exact == core.Conflict {
			return exact, nil
		}
	}
	if tray.BackSupport == core.Conflict {
		return core.Conflict, nil
	}
	if len(board.RequiredCutouts) == 0 || slices.Contains(board.RequiredCutouts, "") {
		return core.Unknown, nil
	}
	var missing []string
	for _, position := range board.RequiredCutouts {
		if !slices.Contains(tray.Cutouts, position) && !slices.Contains(missing, position) {
			missing = append(missing, position)
		}
	}
	if len(missing) == 0 {
		return core.Pass, nil
	}
	if tray.CutoutsComplete {
		return core.Conflict, missing
	}
	return core.Unknown, nil
}
