package manufacturers

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"
)

const (
	maxPDFPages = 150
	maxPageText = 1 << 20
)

func readPDF(body []byte, model ModelSpec, spec PDFSpec) (fields []field, identity *IdentityLabels, err error) {
	// Invalid document structures may be detected by the library as panics.
	defer func() {
		if recover() != nil {
			fields, identity, err = nil, nil, errLayout
		}
	}()
	reader, err := pdf.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil || reader.NumPage() < spec.IdentityPage || reader.NumPage() > maxPDFPages {
		return nil, nil, errLayout
	}
	pages := make([][]string, reader.NumPage())
	var textSize int
	for i := range pages {
		text, err := reader.Page(i + 1).GetPlainText(nil)
		textSize += len(text)
		if err != nil || !present(text) || len(text) > maxPageText || textSize > maxDocumentSize ||
			!utf8.ValidString(text) || strings.ContainsRune(text, '\uFFFD') {
			return nil, nil, errLayout
		}
		pages[i] = strings.Split(text, "\n")
	}
	reported, ok := pdfIdentity(pages, spec)
	if !ok || !matches(model, reported) {
		if ok {
			return nil, &reported, errIdentity
		}
		return nil, nil, errIdentity
	}
	var priorPage, priorEnd int
	for _, section := range spec.Sections {
		if section.Page > len(pages) || section.Page < priorPage {
			return nil, &reported, errLayout
		}
		lines := pages[section.Page-1]
		start := uniqueLine(lines, section.Heading)
		end := uniqueLine(lines, section.End)
		if start < 0 || end <= start+1 || (section.Page == priorPage && start <= priorEnd) {
			return nil, &reported, errLayout
		}
		var rows int
		for _, line := range lines[start+1 : end] {
			if !present(line) {
				continue
			}
			value, ok := pdfField(line, section)
			if !ok {
				return nil, &reported, errLayout
			}
			rows++
			fields = append(fields, value)
		}
		if rows == 0 {
			return nil, &reported, errLayout
		}
		priorPage, priorEnd = section.Page, end
	}
	return fields, &reported, nil
}

func pdfIdentity(pages [][]string, spec PDFSpec) (IdentityLabels, bool) {
	labels := spec.Identity.values()
	values := make([]string, len(labels))
	for i, prefix := range labels {
		for _, line := range pages[spec.IdentityPage-1] {
			if value, ok := strings.CutPrefix(strings.TrimLeft(line, " \t"), prefix); ok {
				value = strings.TrimSpace(value)
				if !present(value) || values[i] != "" {
					return IdentityLabels{}, false
				}
				values[i] = value
			}
		}
		if values[i] == "" {
			return IdentityLabels{}, false
		}
		// Family documents can repeat the exact identity. A different labelled
		// variant anywhere prevents using these sections as one model's data.
		for page, lines := range pages {
			if page+1 == spec.IdentityPage {
				continue
			}
			for _, line := range lines {
				if value, ok := strings.CutPrefix(strings.TrimLeft(line, " \t"), prefix); ok && strings.TrimSpace(value) != values[i] {
					return IdentityLabels{}, false
				}
			}
		}
	}
	return readIdentity(values), true
}

func uniqueLine(lines []string, label string) int {
	match := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == label {
			if match != -1 {
				return -1
			}
			match = i
		}
	}
	return match
}

func pdfField(line string, section PDFSection) (field, bool) {
	cells := strings.Split(line, section.Separator)
	if len(cells) != len(section.Columns) {
		return field{}, false
	}
	value := field{Page: section.Page, RawLine: line, RawCells: cells, SectionComplete: true}
	for i, column := range section.Columns {
		switch column {
		case "name":
			value.Name = cells[i]
		case "value":
			value.Value = &cells[i]
		case "unit":
			value.Unit = optionalUnit(cells[i])
		case "condition":
			value.Condition = strings.TrimSpace(cells[i])
		}
	}
	value.Section = subjectSection(section.Heading, value.Condition)
	return value, present(value.Name)
}
