package normalize

import (
	"encoding/json"
	"slices"
	"strings"
)

var colorLabels = []string{"основной цвет", "цвет, используемый в оформлении", "цвет"}
var colorLineBreaks = strings.NewReplacer("\r", ",", "\n", ",")
var colorSeparators = strings.NewReplacer(" и ", ",", " and ", ",")

func normalizeColor(record observation) *Color {
	for _, name := range colorLabels {
		var chosen *Color
		for _, field := range record.Fields {
			if label(strings.TrimSuffix(strings.TrimSpace(field.Name), ":")) != name || otherColorContext(field.Section) {
				continue
			}
			values := colors(field)
			if len(values) == 0 {
				continue
			}
			if chosen != nil && !slices.Equal(chosen.Values, values) {
				// Conflicting occurrences leave the variant's finish unknown.
				return nil
			}
			if chosen == nil {
				chosen = &Color{Values: values, Evidence: field.evidence(record.RecordRef)}
			}
		}
		if chosen != nil {
			return chosen
		}
	}
	return nil
}

func otherColorContext(section string) bool {
	section = label(section)
	return lightingContext(section) || strings.Contains(section, "упаковк")
}

func lightingContext(text string) bool {
	return strings.Contains(text, "подсветк") || strings.Contains(text, "rgb") || strings.Contains(text, "backlight")
}

func colors(field occurrence) []string {
	items := field.Items
	if len(items) == 0 {
		var text string
		if json.Unmarshal(field.Value, &text) != nil {
			return nil
		}
		items = []string{text}
	}

	var values []string
	for _, item := range items {
		// The collector preserves HTML line breaks in the text when there is no list.
		normalized := label(colorLineBreaks.Replace(item))
		parts := strings.FieldsFunc(colorSeparators.Replace(normalized), func(separator rune) bool {
			return strings.ContainsRune(",;/+", separator)
		})
		for _, part := range parts {
			color := strings.TrimSpace(part)
			if lightingContext(color) {
				continue
			}
			switch color {
			case "чёрно-белый", "черно-белый", "black-white":
				values = append(values, "белый", "чёрный")
				continue
			case "", "-", "нет", "не указан", "не указано":
				continue
			case "black", "черный", "чёрный":
				color = "чёрный"
			case "white", "белый":
				color = "белый"
			}
			values = append(values, color)
		}
	}
	slices.Sort(values)
	return slices.Compact(values)
}
