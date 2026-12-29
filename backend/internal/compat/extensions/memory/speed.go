package memory

// SpeedUnit describes the meaning of the source field, including the context
// needed to interpret a manufacturer's MHz label on a DDR speed class.
type SpeedUnit string

const (
	DDRClass       SpeedUnit = "DDR class"
	Transfers      SpeedUnit = "MT/s"
	DDRClassMHz    SpeedUnit = "DDR class labelled MHz"
	DDRClockMHz    SpeedUnit = "DDR clock MHz"
	UnqualifiedMHz SpeedUnit = "MHz"
)

type SourceSpeed struct {
	Value uint
	Unit  SpeedUnit
}

type Speed struct {
	SourceSpeed
	MTs uint // Zero when the source needs clarification.
}

func NormalizeSpeed(source SourceSpeed) Speed {
	result := Speed{SourceSpeed: source}
	switch source.Unit {
	case DDRClass, Transfers, DDRClassMHz:
		result.MTs = source.Value
	case DDRClockMHz:
		if source.Value <= ^uint(0)/2 {
			result.MTs = source.Value * 2
		}
	}
	return result
}
