package normalize

import (
	"bytes"
	"encoding/json"
	"math/big"
	"regexp"
	"strings"
)

var decimal = regexp.MustCompile("^[+-]?[0-9]+(?:[.,][0-9]+)?$")

func absent(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return true
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return false
	}
	text = label(text)
	return text == "" || text == "-"
}

func normalizeValue(evidence Evidence, targetUnit string) (Value, bool) {
	var unit string
	if evidence.Unit != nil {
		unit = strings.TrimSpace(*evidence.Unit)
	}
	data := evidence.Original
	var text string
	if json.Unmarshal(data, &text) != nil {
		text = string(data)
	}
	text = strings.TrimSpace(text)
	if targetUnit != "" {
		normalized, ok := normalizeMeasurement(text, unit, targetUnit)
		if !ok {
			return Value{}, false
		}
		return Value{Data: normalized, Unit: targetUnit, Evidence: evidence}, true
	}

	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		return Value{}, false
	}
	return Value{Data: compact.Bytes(), Unit: unit, Evidence: evidence}, true
}

func normalizeMeasurement(text, unit, target string) (json.RawMessage, bool) {
	if target == "CFM" && (unit == "" || unit == target) {
		if number, found := strings.CutSuffix(text, " CFM"); found {
			text, unit = strings.TrimSpace(number), target
		}
	}
	if !decimal.MatchString(text) {
		return nil, false
	}
	normalized := strings.ReplaceAll(text, ",", ".")
	number, ok := new(big.Rat).SetString(normalized)
	if !ok {
		return nil, false
	}

	var places int
	if _, fraction, ok := strings.Cut(normalized, "."); ok {
		places = len(fraction)
	}
	unit, target = comparableUnit(unit), comparableUnit(target)
	switch {
	case unit == target:
	case unit == "cm" && target == "mm":
		number.Mul(number, big.NewRat(10, 1))
	case unit == "mm" && target == "cm":
		number.Quo(number, big.NewRat(10, 1))
		places++
	default:
		return nil, false
	}
	converted := number.FloatString(places)
	if places > 0 {
		converted = strings.TrimRight(strings.TrimRight(converted, "0"), ".")
	}
	return json.RawMessage(converted), true
}

func comparableUnit(unit string) string {
	unit = strings.TrimSpace(unit)
	switch strings.ToLower(unit) {
	case "mm", "мм":
		return "mm"
	case "cm", "см":
		return "cm"
	default:
		// Other units are exact. Case can distinguish bits from bytes.
		return unit
	}
}

func equalValue(first, second Value) bool {
	return comparableUnit(first.Unit) == comparableUnit(second.Unit) && bytes.Equal(first.Data, second.Data)
}
