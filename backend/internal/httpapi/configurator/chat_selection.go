package configurator

import (
	"crypto/rand"
	"fmt"
	"slices"
	"strings"

	"github.com/pocketbase/pocketbase/core"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/build/service"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/query"
)

type choices struct {
	products map[string]query.Product
	cheapest map[string]string
	allowed  map[string]string
	cards    []map[string]any
}

func shortlist(app core.App, snap index.Snapshot, city, text string, products map[string]query.Product) (choices, error) {
	c := choices{products: products, cheapest: map[string]string{}, allowed: map[string]string{}}
	text = strings.ToLower(text)
	for _, cat := range query.BaseCategories() {
		page, err := query.Search(app, snap, query.Criteria{Category: cat, CityID: city, Sort: query.PriceAsc, Limit: 100}, "")
		if err != nil {
			return c, err
		}
		items := slices.DeleteFunc(page.Items, func(p query.Product) bool {
			return !p.Selectable || p.PriceKzt == nil || *p.PriceKzt <= 0 || p.Availability == "unavailable"
		})
		if len(items) == 0 {
			continue
		}
		c.cheapest[cat] = items[0].SKU
		type match struct{ idx, score int }
		ranks := make([]match, 0, len(items))
		for i, p := range items {
			score := 0
			name := strings.ToLower(p.Title)
			for _, word := range strings.Fields(text) {
				word = strings.Trim(word, ".,!?()")
				if len([]rune(word)) >= 4 && strings.Contains(name, word) {
					score++
				}
			}
			if strings.Contains(text, strings.ToLower(p.SKU)) {
				score += 100
			}
			ranks = append(ranks, match{i, score})
		}
		slices.SortStableFunc(ranks, func(a, b match) int { return b.score - a.score })
		// Keep both a price spread and the closest text matches. Never send the entire catalog.
		n := len(items)
		for _, i := range []int{0, ranks[0].idx, ranks[min(1, n-1)].idx, n / 4, n / 2, 3 * n / 4, n - 1} {
			p := items[i]
			if c.allowed[p.SKU] != "" {
				continue
			}
			c.products[p.SKU] = p
			c.allowed[p.SKU] = cat
			c.cards = append(c.cards, describe(p, i == ranks[0].idx || i == ranks[min(1, n-1)].idx))
		}
	}
	return c, nil
}

type variant struct {
	ID           string        `json:"id"`
	Groups       []string      `json:"groups"`
	Build        service.Build `json:"build"`
	Differences  []string      `json:"differences"`
	Alternatives []variant     `json:"alternatives"`
	Evidence     []string      `json:"evidence"`
	Caveats      []string      `json:"caveats"`
}

func asVariant(b service.Build, group, why string, old service.Build) variant {
	v := variant{rand.Text(), []string{group}, b, []string{}, []variant{}, []string{}, []string{"Наличие в городе и полная совместимость не подтверждены."}}
	for _, recommendation := range b.Recommendations {
		v.Caveats = append(v.Caveats, recommendation.Text)
	}
	if why != "" {
		v.Differences = append(v.Differences, cut(why, 450))
	}
	for _, l := range b.Lines {
		if l.Product.ReviewRequired {
			v.Caveats = append(v.Caveats, "Требуется сверка — "+l.Product.Title)
		}
		if l.SKU == "162621" {
			v.Caveats = append(v.Caveats, "В карточке кулера указано LGA1700. Перед покупкой проверьте наличие крепления AM5.")
		}
		for _, prev := range old.Lines {
			if prev.ID == l.ID && prev.SKU != l.SKU && prev.Product != nil {
				v.Differences = append(v.Differences, prev.Product.Title+" → "+l.Product.Title)
			}
		}
	}
	return v
}

func (c choices) calculate(base service.Build, lines []service.Line) (service.Build, bool) {
	base.Lines = service.Resolve(lines, c.products)
	b, err := service.Calculate(base, service.PilotChecks)
	return b, err == nil && !b.IncompletePrice && b.KnownTotalKzt != nil && !slices.ContainsFunc(b.Checks, func(ch service.Check) bool { return ch.State == false })
}
func (c choices) valid(picks map[string]string) bool {
	for cat, sku := range picks {
		if cat == "" || c.allowed[sku] != cat {
			return false
		}
	}
	return true
}
func (c choices) lines(base service.Build, s suggestion) ([]service.Line, []int, bool) {
	var lines []service.Line
	var added []int
	seen := map[string]bool{}
	for _, l := range base.Lines {
		if l.Product == nil {
			return nil, nil, false
		}
		cat := l.Product.Category
		if sku, ok := s.Main[cat]; ok && s.Mode == "replace" {
			if l.Owned || seen[cat] || l.SKU == sku {
				return nil, nil, false
			}
			l.SKU = sku
		}
		seen[cat] = true
		lines = append(lines, l.Line)
	}
	if s.Mode == "replace" {
		for cat := range s.Main {
			if !seen[cat] {
				return nil, nil, false
			}
		}
		return lines, nil, len(s.Main) > 0
	}
	for _, cat := range query.BaseCategories() {
		if seen[cat] {
			continue
		}
		sku := s.Main[cat]
		if sku == "" {
			sku = c.cheapest[cat]
		}
		if sku == "" || c.allowed[sku] != cat {
			return nil, nil, false
		}
		added = append(added, len(lines))
		lines = append(lines, service.Line{ID: rand.Text(), SKU: sku, Quantity: 1})
	}
	return lines, added, len(added) > 0
}

// Try at most 2^8 combinations: proposed parts or the least expensive in
// each missing category. Never economize by modifying a user's existing lines.
func (c choices) fit(base service.Build, lines []service.Line, added []int) (service.Build, bool, bool) {
	var best, cheapest service.Build
	changes := len(added) + 1
	for mask := 0; mask < 1<<len(added); mask++ {
		options := slices.Clone(lines)
		changed := 0
		for bit, pos := range added {
			if mask&(1<<bit) != 0 {
				alt := c.cheapest[c.allowed[options[pos].SKU]]
				if alt != options[pos].SKU {
					options[pos].SKU = alt
					changed++
				}
			}
		}
		b, ok := c.calculate(base, options)
		if !ok {
			continue
		}
		if cheapest.KnownTotalKzt == nil || *b.KnownTotalKzt < *cheapest.KnownTotalKzt {
			cheapest = b
		}
		if b.OverBudgetKzt != nil && *b.OverBudgetKzt > 0 {
			continue
		}
		if changed == 0 {
			return b, true, false
		}
		if changed < changes || (changed == changes && *b.KnownTotalKzt < *best.KnownTotalKzt) {
			best = b
			changes = changed
		}
	}
	if best.KnownTotalKzt != nil {
		return best, true, true
	}
	return cheapest, false, false
}

func (c choices) recommend(base service.Build, s suggestion) (string, []variant) {
	none := []variant{}
	if s.Mode == "answer" || s.Mode == "clarify" {
		text := cut(s.Text, 2400)
		for _, sku := range s.Refs[:min(len(s.Refs), 4)] {
			if p, ok := c.products[sku]; ok && p.PriceKzt != nil {
				if p.ReviewRequired {
					text += "\nТребуется сверка характеристик производителя."
				}
				text += fmt.Sprintf("\n%s · %s · %d ₸", p.Title, p.SKU, *p.PriceKzt)
			}
		}
		for _, check := range base.Checks {
			if check.State == false && check.Reason != nil {
				text += "\nКонфликт в текущей сборке. " + *check.Reason
			}
		}
		return text, none
	}
	if s.Mode == "build" {
		if base.Needs.BudgetKzt == nil {
			return "Какой бюджет заложить на покупку в тенге?", none
		}
		if base.Needs.Goal == nil || strings.TrimSpace(*base.Needs.Goal) == "" {
			return "Для каких игр или задач нужен ПК?", none
		}
	}
	if !c.valid(s.Main) {
		return "Не удалось подтвердить артикулы в каталоге. Уточните модель или повторите подбор.", none
	}
	lines, added, ok := c.lines(base, s)
	if !ok {
		if s.Mode == "replace" {
			return "Для замены выберите одну позицию к покупке. Собственные детали сохраняются.", none
		}
		names := map[string]string{"gpu": "видеокарта", "cpu": "процессор", "case": "корпус", "cooling": "охлаждение", "motherboard": "материнская плата", "memory": "оперативная память", "storage": "накопитель", "psu": "блок питания"}
		for _, line := range base.Lines {
			if line.Product == nil {
				return "В сборке есть артикул вне текущего каталога. Проверьте его в конфигураторе.", none
			}
			delete(names, line.Product.Category)
		}
		var missing []string
		for _, cat := range query.BaseCategories() {
			if names[cat] != "" && s.Main[cat] == "" && c.cheapest[cat] == "" {
				missing = append(missing, names[cat])
			}
		}
		if len(missing) > 0 {
			return "Нет доступных товаров с ценой по следующим категориям: " + strings.Join(missing, ", ") + ". Можно указать собственные детали в конфигураторе.", none
		}
		return "Все основные категории уже заполнены. Можно проверить сборку или указать желаемую замену.", none
	}
	main, ok, adjusted := c.fit(base, lines, added)
	if !ok {
		if main.KnownTotalKzt != nil && main.OverBudgetKzt != nil {
			return fmt.Sprintf("В заданный бюджет уложиться не удалось. Найденный вариант стоит %d ₸. Понадобится ещё %d ₸.", *main.KnownTotalKzt, *main.OverBudgetKzt), []variant{asVariant(main, "maximum", "Вариант сверх бюджета", base)}
		}
		return "Не получилось подобрать вариант без известных конфликтов и неизвестных цен. Проверьте уже выбранные детали.", none
	}
	if adjusted {
		s.Why = "Часть компонентов заменена более доступными вариантами для соблюдения бюджета и ограничений корпуса."
	}
	vs := []variant{asVariant(main, "optimal", s.Why, base)}
	text := "Проверьте состав и предупреждения перед применением."
	if len(s.Upgrade) == 1 && s.Benefit != "" && c.valid(s.Upgrade) && !adjusted {
		var next []service.Line
		count := 0
		for _, l := range main.Lines {
			if sku, yes := s.Upgrade[l.Product.Category]; yes && !l.Owned && !l.Product.ReviewRequired && !c.products[sku].ReviewRequired && l.SKU != sku {
				count++
				l.SKU = sku
			}
			next = append(next, l.Line)
		}
		if b, valid := c.calculate(main, next); count == 1 && valid && *b.KnownTotalKzt > *main.KnownTotalKzt {
			vs = append(vs, asVariant(b, "maximum", s.Benefit, main))
		}
	}
	return text, vs
}
