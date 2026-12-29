package manufacturers

import (
	"errors"
	"slices"
	"strings"

	"github.com/gocolly/colly/v2"
)

var (
	errLayout   = errors.New("unrecognized document layout")
	errIdentity = errors.New("document does not identify the assigned model")
)

type parseHTML func(*colly.HTMLElement, ModelSpec) ([]field, *IdentityLabels, error)

func readHTML(root *colly.HTMLElement, model ModelSpec, spec HTMLSpec) ([]field, *IdentityLabels, error) {
	product, identity, err := htmlProduct(root, spec.Root, model, spec.Identity)
	if err != nil {
		return nil, identity, err
	}
	var fields []field
	for _, section := range spec.Sections {
		var groups int
		product.ForEach(section.Root, func(_ int, group *colly.HTMLElement) {
			groups++
			heading, ok := singleText(group, section.Heading)
			if !ok || !present(heading) {
				err = errLayout
				return
			}
			rows, rowErr := readHTMLRows(group, section, heading)
			if rowErr != nil {
				err = rowErr
				return
			}
			fields = append(fields, rows...)
		})
		if groups == 0 || err != nil {
			return nil, identity, errLayout
		}
	}
	return fields, identity, nil
}

func readHTMLRows(group *colly.HTMLElement, section HTMLSection, heading string) ([]field, error) {
	var container *colly.HTMLElement
	if section.RowsContainer != "" {
		container = singleElement(group, section.RowsContainer)
		if container == nil || !containsOnlyRows(container) {
			return nil, errLayout
		}
	}
	var fields []field
	valid := true
	group.ForEach(section.Rows, func(_ int, row *colly.HTMLElement) {
		if container != nil && row.DOM.Parent().Get(0) != container.DOM.Get(0) {
			valid = false
			return
		}
		value, ok := htmlField(row, section, heading)
		if !ok {
			valid = false
			return
		}
		value.SectionComplete = container != nil
		fields = append(fields, value)
	})
	if !valid || len(fields) == 0 || (container != nil && container.DOM.Children().Length() != len(fields)) {
		return nil, errLayout
	}
	return fields, nil
}

func containsOnlyRows(container *colly.HTMLElement) bool {
	contents := container.DOM.Contents()
	for i := range contents.Length() {
		item := contents.Eq(i)
		if !item.Is("*") && present(item.Text()) {
			return false
		}
	}
	return true
}

func htmlField(row *colly.HTMLElement, spec HTMLSection, heading string) (field, bool) {
	name, nameOK := singleText(row, spec.Name)
	value, valueOK := singleText(row, spec.Value)
	condition, conditionOK := optionalText(row, spec.Condition)
	unit, unitOK := optionalText(row, spec.Unit)
	if !nameOK || !present(name) || !valueOK || !conditionOK || !unitOK {
		return field{}, false
	}
	return field{
		Section: subjectSection(heading, condition), Name: name, Value: &value, Unit: optionalUnit(unit),
		Condition: strings.TrimSpace(condition), RawLine: row.DOM.Text(),
	}, true
}

func readSupportTable(root *colly.HTMLElement, model ModelSpec, spec SupportTableSpec) ([]field, *IdentityLabels, error) {
	product, identity, err := htmlProduct(root, spec.Root, model, spec.Identity)
	if err != nil {
		return nil, identity, err
	}
	heading, ok := singleText(product, spec.Heading)
	table := singleElement(product, spec.Table)
	if !ok || !present(heading) || table == nil || table.Name != "table" {
		return nil, identity, errLayout
	}
	head := table.DOM.ChildrenFiltered("thead").Children()
	if head.Length() != 1 || !head.Is("tr") || table.DOM.ChildrenFiltered("tbody").Length() != 1 ||
		table.DOM.Find("[colspan], [rowspan], table").Length() != 0 {
		return nil, identity, errLayout
	}
	headers := head.Children()
	var names []string
	for i := range headers.Length() {
		if !headers.Eq(i).Is("th") {
			return nil, identity, errLayout
		}
		names = append(names, headers.Eq(i).Text())
	}
	trimmed := make([]string, len(names))
	for i, name := range names {
		trimmed[i] = strings.TrimSpace(name)
	}
	if !slices.Equal(trimmed, spec.Headers) {
		return nil, identity, errLayout
	}
	body := table.DOM.ChildrenFiltered("tbody").Children()
	if body.Length() == 0 {
		return nil, identity, errLayout
	}
	var fields []field
	for i := range body.Length() {
		row := body.Eq(i)
		cells := row.Children()
		if !row.Is("tr") || cells.Length() != len(names) {
			return nil, identity, errLayout
		}
		raw := make([]string, len(names))
		for j := range cells.Length() {
			if !cells.Eq(j).Is("td, th") {
				return nil, identity, errLayout
			}
			raw[j] = cells.Eq(j).Text()
		}
		condition := strings.TrimSpace(raw[spec.ConditionColumn])
		if condition == "" {
			return nil, identity, errLayout
		}
		for j, name := range names {
			fields = append(fields, field{
				Section: subjectSection(heading, condition), Condition: condition, Name: name, Value: &raw[j],
				RawCells: raw, RawLine: row.Text(), SectionComplete: true,
			})
		}
	}
	return fields, identity, nil
}

func htmlProduct(root *colly.HTMLElement, selector string, model ModelSpec, labels IdentityLabels) (*colly.HTMLElement, *IdentityLabels, error) {
	product := singleElement(root, selector)
	if product == nil {
		return nil, nil, errLayout
	}
	values := make([]string, 0, 5)
	for _, label := range labels.values() {
		value, ok := singleText(product, label)
		if !ok || !present(value) {
			return nil, nil, errIdentity
		}
		values = append(values, strings.TrimSpace(value))
	}
	identity := readIdentity(values)
	if !matches(model, identity) {
		return nil, &identity, errIdentity
	}
	return product, &identity, nil
}

func readIdentity(values []string) IdentityLabels {
	return IdentityLabels{
		ManufacturerCode: values[0], Revision: values[1], Brand: values[2], Variant: values[3], DocumentRevision: values[4],
	}
}

func matches(model ModelSpec, reported IdentityLabels) bool {
	return model.ManufacturerCode == reported.ManufacturerCode && model.Revision == reported.Revision &&
		model.Brand == reported.Brand && model.Variant == reported.Variant
}

func singleElement(root *colly.HTMLElement, selector string) *colly.HTMLElement {
	var result *colly.HTMLElement
	var matches int
	root.ForEach(selector, func(_ int, element *colly.HTMLElement) { result = element; matches++ })
	if matches != 1 {
		return nil
	}
	return result
}

func singleText(root *colly.HTMLElement, selector string) (string, bool) {
	element := singleElement(root, selector)
	if element == nil {
		return "", false
	}
	return element.DOM.Text(), true
}

func optionalText(root *colly.HTMLElement, selector string) (string, bool) {
	if selector == "" {
		return "", true
	}
	return singleText(root, selector)
}

func optionalUnit(raw string) *string {
	if raw == "" {
		return nil
	}
	return &raw
}

func subjectSection(section, condition string) string {
	condition = strings.TrimSpace(condition)
	if condition == "" {
		return section
	}
	return strings.TrimSpace(section) + " / " + condition
}
