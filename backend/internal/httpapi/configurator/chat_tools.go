package configurator

import (
	stdcontext "context"
	"encoding/json"
	"errors"
	"log"
	"regexp"
	"strconv"
	"strings"

	"github.com/pocketbase/pocketbase/core"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/build/service"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/query"
)

var catalogTools = json.RawMessage(`[
  {"type":"function","function":{"name":"search_catalog","description":"Найти товары в опубликованном каталоге. query — часть названия, SKU или артикул; пустая строка даёт товары категории по возрастанию цены.","parameters":{"type":"object","properties":{"category":{"type":"string","enum":["gpu","memory","cpu","motherboard","cooling","storage","case","psu","sound","accessories","peripherals"]},"query":{"type":"string"}},"required":["category","query"]}}},
  {"type":"function","function":{"name":"preview_build","description":"Проверить и показать полный вариант или замену из найденных SKU. Возвращает цену и предупреждения; сборка применяется только пользователем.","parameters":{"type":"object","properties":{"mode":{"type":"string","enum":["build","replace"]},"parts":{"type":"object","additionalProperties":{"type":"string"}},"goal":{"type":"string"},"budgetKzt":{"type":"integer"}},"required":["mode","parts"]}}}
]`)

type chatCatalog struct {
	app             core.App
	snapshot        index.Snapshot
	city            string
	base            service.Build
	candidates      choices
	variants        []variant
	fullBuild       bool
	intent          string
	requestBudget   *int64
	replaceCategory string
}

func (catalog *chatCatalog) call(call toolCall) any {
	if len(call.Function.Arguments) > 4096 {
		return map[string]string{"error": "Слишком длинные аргументы запроса."}
	}
	switch call.Function.Name {
	case "search_catalog":
		return catalog.search(call.Function.Arguments)
	case "preview_build":
		return catalog.preview(call.Function.Arguments)
	default:
		return map[string]string{"error": "Инструмент недоступен."}
	}
}

func (catalog *chatCatalog) search(arguments string) any {
	var input struct{ Category, Query string }
	if json.Unmarshal([]byte(arguments), &input) != nil || !query.ValidCategory(input.Category) || len([]rune(input.Query)) > 120 {
		return map[string]string{"error": "Укажите категорию и короткую строку поиска."}
	}
	page, err := query.Search(catalog.app, catalog.snapshot, query.Criteria{
		Category: input.Category, CityID: catalog.city, Text: input.Query, Limit: 12, Sort: query.PriceAsc,
	}, "")
	if err != nil {
		return map[string]string{"error": "Каталог категории сейчас недоступен."}
	}
	cards := make([]map[string]any, 0, len(page.Items))
	for _, product := range page.Items {
		card := describe(product, true)
		card["availability"] = product.Availability
		if product.ManufacturerCode != nil {
			card["manufacturerCode"] = cut(*product.ManufacturerCode, 100)
		}
		cards = append(cards, card)
		if product.Selectable && product.PriceKzt != nil && *product.PriceKzt > 0 && product.Availability != "unavailable" {
			catalog.candidates.products[product.SKU] = product
			catalog.candidates.allowed[product.SKU] = product.Category
		}
	}
	return map[string]any{"items": cards, "more": page.NextCursor != nil}
}

func (catalog *chatCatalog) preview(arguments string) any {
	var input struct {
		Mode      string
		Parts     map[string]string
		Goal      *string
		BudgetKzt *int64
	}
	if json.Unmarshal([]byte(arguments), &input) != nil || len(input.Parts) == 0 || len(input.Parts) > 8 ||
		(input.Mode != "build" && input.Mode != "replace") || !catalog.candidates.valid(input.Parts) ||
		(input.BudgetKzt != nil && (*input.BudgetKzt < 1 || *input.BudgetKzt > 1<<53-1)) {
		return map[string]string{"error": "Укажите найденные SKU по категориям для проверки."}
	}
	proposal := suggestion{Mode: input.Mode, Main: input.Parts, Goal: input.Goal, BudgetKzt: input.BudgetKzt}
	if catalog.intent == "build" && catalog.fullBuild {
		proposal.Mode = "build"
	}
	if proposal.Mode != catalog.intent {
		return map[string]string{"error": "Уточните, какую сборку или замену просит пользователь."}
	}
	if proposal.Mode == "replace" {
		if len(input.Parts) != 1 || input.Parts[catalog.replaceCategory] == "" {
			return map[string]string{"error": "Укажите только запрошенную категорию замены."}
		}
		proposal.Goal = nil
		proposal.BudgetKzt = catalog.requestBudget
	} else {
		if catalog.base.Needs.BudgetKzt != nil {
			proposal.BudgetKzt = catalog.base.Needs.BudgetKzt
		}
		if catalog.base.Needs.Goal != nil {
			proposal.Goal = catalog.base.Needs.Goal
		}
	}
	message, variants := catalog.candidates.recommend(withSuggestedNeeds(catalog.base, proposal), proposal)
	if len(variants) == 0 {
		return map[string]any{"message": message, "previewAvailable": false}
	}
	catalog.variants = variants
	parts := make([]map[string]string, 0, len(variants[0].Build.Lines))
	for _, line := range variants[0].Build.Lines {
		parts = append(parts, map[string]string{"sku": line.SKU, "category": line.Product.Category, "title": line.Product.Title})
	}
	return map[string]any{
		"message": message, "previewAvailable": true, "parts": parts, "totalKzt": variants[0].Build.KnownTotalKzt,
		"overBudgetKzt": variants[0].Build.OverBudgetKzt, "warnings": variants[0].Caveats,
	}
}

var (
	fullRequest      = regexp.MustCompile("(?i)^(?:пожалуйста[, ]+|помоги(?:те)? +)?(?:собери(?:те)?|собрать|подбери(?:те)?|подобрать|build|assemble) +(?:мне +|me +)?(?:игровой +|a gaming +|a +)?(?:пк|компьютер|сборку|pc)(?:[ ,.!?]|$)")
	continuation     = regexp.MustCompile("(?i)^(?:полностью|целиком|весь пк|полную сборку)(?: +(?:приложи|покажи|собери))?[.!?]*$")
	kztAmount        = regexp.MustCompile("(?i)(?:^|[^\\p{L}\\p{N}])([0-9][0-9   ]*) *(?:₸|тенге|тг|kzt)")
	budgetChange     = regexp.MustCompile("(?i)^(?:(не|not|don't) +)?(?:повысь(?:те)?|повышай(?:те)?|увеличь(?:те)?|подними(?:те)?|снизь(?:те)?|измени(?:те)?|меняй(?:те)?|установи(?:те)?|increase|raise|lower|set|change) +(?:общий +|the +)?(?:бюджет|budget)(?: *(?:до|в|to)? *[:=]? *[0-9][0-9   ]* *(?:₸|тенге|тг|kzt))?$")
	requestPrefix    = regexp.MustCompile("(?i)^(?:пожалуйста|мож(?:ешь|ете|но)|хочу|please|(?:could|can|would) you|i (?:want|would like) to)[, ]+")
	requestSeparator = regexp.MustCompile("(?i)[,;]+| +(?:и|но|and|but) +")
	withdrawal       = regexp.MustCompile("(?i)(?:^|[^\\p{L}])(?:хотя нет|передумал(?:а)?|отменяю|отмени(?:те)?|оставь(?:те)? как есть|never mind|cancel|keep it as is)(?:[^\\p{L}]|$)")
	buildGoal        = regexp.MustCompile("(?i)для +(.+?)(?: +(?:до|за|на|с бюджетом) +[0-9]|[,!.?]|$)")
	replaceAction    = regexp.MustCompile("(?i)^(?:пожалуйста +)?(?:замени(?:те)?|поменяй(?:те)?|поставь(?:те)?|обнови(?:те)?|заменить|replace|swap|upgrade) +")
	replaceEnding    = regexp.MustCompile("(?i) +(?:замени(?:те)?|поменяй(?:те)?|поставь(?:те)?|обнови(?:те)?)$")
	negation         = regexp.MustCompile("(?i)(?:^|[^\\p{L}])(?:не|никогда|not|never|don't)(?:[^\\p{L}]|$)")
	confirmation     = regexp.MustCompile("(?i)^(?:да[, ]+)?(?:давай(?:те)?|выбираю|беру) +(?:его|её|ее|этот вариант|эту модель)[.!]*$")
)

func normalizeRequest(text string) string {
	text = strings.ToLower(strings.TrimSpace(text))
	for requestPrefix.MatchString(text) {
		text = requestPrefix.ReplaceAllString(text, "")
	}
	return text
}

// Each clause must support the same replacement or constrain its budget.
// An unrecognized qualification can withdraw permission, so clarify it.
func replacementRequest(text string) (string, *int64) {
	if withdrawal.MatchString(text) {
		return "", nil
	}
	var category string
	var budget *int64
	budgetSeen := false
	for _, part := range requestSeparator.Split(normalizeRequest(text), -1) {
		clause := strings.Trim(part, " .!?")
		if clause == "" || clause == "пожалуйста" || clause == "please" {
			continue
		}
		if match := budgetChange.FindStringSubmatch(clause); match != nil {
			if budgetSeen {
				return "", nil
			}
			budgetSeen = true
			if match[1] == "" {
				budget = chatBudget(clause)
				if budget == nil {
					return "", nil
				}
			}
			continue
		}
		if category != "" {
			return "", nil
		}
		category = replacementCategory(clause)
		if category == "" {
			return "", nil
		}
	}
	return category, budget
}

func replacementCategory(clause string) string {
	if negation.MatchString(clause) || !(replaceAction.MatchString(clause) || replaceEnding.MatchString(clause)) {
		return ""
	}
	target := replaceAction.ReplaceAllString(clause, "")
	target = replaceEnding.ReplaceAllString(target, "")
	for category, names := range replacementTargets {
		if names.MatchString(target) {
			return category
		}
	}
	return ""
}

var replacementTargets = map[string]*regexp.Regexp{
	"gpu":         regexp.MustCompile(`^(?:видеокарт\p{L}*|gpu)(?: |$)`),
	"cpu":         regexp.MustCompile(`^(?:процессор\p{L}*|cpu)(?: |$)`),
	"motherboard": regexp.MustCompile(`^(?:материнск\p{L}+ плат\p{L}*|плат\p{L}*|motherboard)(?: |$)`),
	"memory":      regexp.MustCompile(`^(?:озу|оперативн\p{L}+ памят\p{L}*|ram)(?: |$)`),
	"storage":     regexp.MustCompile(`^(?:накопител\p{L}*|ssd)(?: |$)`),
	"cooling":     regexp.MustCompile(`^(?:кулер\p{L}*|охлаждени\p{L}*|cooler)(?: |$)`),
	"case":        regexp.MustCompile(`^(?:корпус\p{L}*|case)(?: |$)`),
	"psu":         regexp.MustCompile(`^(?:блок\p{L}* питания|бп|psu)(?: |$)`),
}

func (catalog *chatCatalog) confirmedReplacement(input chatInput) string {
	history := input.History
	if len(history) < 2 || history[len(history)-2].Role != "user" || history[len(history)-1].Role != "assistant" {
		return ""
	}
	category, budget := replacementRequest(history[len(history)-2].Content)
	previous := history[len(history)-1]
	offers := previous.ProposalSKUs
	if category == "" || len(offers) != 1 || previous.ProposalRevision == nil ||
		*previous.ProposalRevision != catalog.base.Revision-1 {
		return ""
	}
	selected := make(map[string]bool, len(catalog.base.Lines))
	for _, line := range catalog.base.Lines {
		selected[line.SKU] = true
	}
	sku := ""
	for _, item := range offers[0] {
		if !selected[item] {
			if sku != "" {
				return ""
			}
			sku = item
		}
	}
	if sku == "" {
		return ""
	}
	if catalog.candidates.allowed[sku] != category && catalog.app != nil {
		arguments, _ := json.Marshal(map[string]string{"category": category, "query": sku})
		catalog.search(string(arguments))
	}
	catalog.intent, catalog.replaceCategory = "replace", category
	catalog.requestBudget = budget
	args, _ := json.Marshal(map[string]any{"mode": "replace", "parts": map[string]string{category: sku}})
	catalog.preview(string(args))
	if len(catalog.variants) == 1 {
		return "Проверьте предложенную замену и подтвердите её кнопкой «Применить сборку»."
	}
	return ""
}

// A follow-up can reuse an explicit request, never a price in an assistant response.
func (catalog *chatCatalog) identifyBuild(input chatInput) {
	text := strings.TrimSpace(input.Message)
	if continuation.MatchString(text) {
		for i := len(input.History) - 1; i >= 0; i-- {
			if input.History[i].Role == "user" && !continuation.MatchString(strings.TrimSpace(input.History[i].Content)) {
				text = input.History[i].Content
				break
			}
		}
	}
	catalog.fullBuild = fullRequest.MatchString(normalizeRequest(text)) && !withdrawal.MatchString(text)
	if !catalog.fullBuild {
		return
	}
	needs := &catalog.base.Needs
	if amount := chatBudget(text); amount != nil {
		needs.BudgetKzt = amount
	}
	if m := buildGoal.FindStringSubmatch(text); m != nil {
		goal := strings.TrimSpace(kztAmount.ReplaceAllString(m[1], " "))
		if goal != "" {
			needs.Goal = new(cut(goal, 240))
		}
	}
}

func chatBudget(text string) *int64 {
	m := kztAmount.FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	amount, err := strconv.ParseInt(strings.Join(strings.Fields(m[1]), ""), 10, 64)
	if err != nil || amount < 1 || amount >= 1<<53 {
		return nil
	}
	return &amount
}

func (p provider) catalogAnswer(ctx stdcontext.Context, input chatInput, catalog *chatCatalog) string {
	const clarify = "Уточните, что вы хотите подобрать или проверить в сборке ПК."
	if confirmation.MatchString(strings.TrimSpace(input.Message)) {
		if answer := catalog.confirmedReplacement(input); answer != "" {
			return answer
		}
		return clarify
	}
	if p.ready() {
		catalog.intent = p.currentIntent(ctx, input.Message)
		switch catalog.intent {
		case "outside":
			return "Я могу помочь с подбором комплектующих и проверкой сборки ПК."
		case "replace":
			catalog.replaceCategory, catalog.requestBudget = replacementRequest(input.Message)
			if catalog.replaceCategory == "" {
				return clarify
			}
		case "build", "consult":
		default:
			return clarify
		}
	} else {
		catalog.intent = "build"
	}
	if catalog.intent == "build" {
		catalog.identifyBuild(input)
		if p.ready() && !catalog.fullBuild {
			return clarify
		}
	}
	answer, failed := p.providerAnswer(ctx, input, catalog)
	if catalog.intent == "replace" && !failed {
		if len(catalog.variants) == 0 {
			return "Не удалось подтвердить замену в каталоге. Уточните модель или требования к детали."
		}
		return "Предпросмотр замены готов. Проверьте состав и подтвердите замену кнопкой «Применить сборку»."
	}
	if failed || !catalog.fullBuild || len(catalog.variants) > 0 {
		return answer
	}
	if catalog.base.Needs.Goal == nil || catalog.base.Needs.BudgetKzt == nil {
		if p.ready() {
			return answer
		}
		question, _ := catalog.candidates.recommend(catalog.base, suggestion{Mode: "build"})
		return question
	}
	// With no tool result, use the same checked preview path. Do not apply
	// the proposal or save its budget until the user accepts it.
	picks := make(map[string]string)
	for sku, category := range catalog.candidates.allowed {
		p := catalog.candidates.products[sku]
		if p.ReviewRequired || p.PriceKzt == nil {
			continue
		}
		prev, exists := picks[category]
		if !exists || *p.PriceKzt < *catalog.candidates.products[prev].PriceKzt ||
			(*p.PriceKzt == *catalog.candidates.products[prev].PriceKzt && sku < prev) {
			picks[category] = sku
		}
	}
	text, variants := catalog.candidates.recommend(catalog.base, suggestion{Mode: "build", Main: picks, Why: "Базовый вариант из доступных товаров с ценой. Проверьте соответствие вашим задачам."})
	catalog.variants = variants
	if len(variants) > 0 {
		return "Базовый подбор по каталогу. " + text
	}
	return text
}

func (p provider) providerAnswer(ctx stdcontext.Context, input chatInput, catalog *chatCatalog) (string, bool) {
	const fallback = "Сейчас консультант не смог обработать запрос. Выбранные компоненты сохранены. Можно повторить запрос или продолжить подбор в конфигураторе."
	if !p.ready() {
		return fallback, false
	}
	messages, err := chatMessages(input, catalog.base, catalog.candidates.cards)
	if err != nil {
		return fallback, true
	}
	answer, err := p.runCatalogChat(ctx, messages, catalog)
	if err != nil || ctx.Err() != nil {
		log.Printf("chat catalog reply: %v", err)
		catalog.variants = []variant{}
		return fallback, true
	}
	if strings.TrimSpace(answer) != "" {
		return cut(strings.TrimSpace(answer), 4500), false
	}
	return fallback, false
}

func (p provider) runCatalogChat(ctx stdcontext.Context, messages []chatMessage, catalog *chatCatalog) (string, error) {
	const maxToolCalls = 12
	const finalInstruction = "Заверши ответ на текущий запрос из поля message. Используй полученные данные, не приписывай пользователю новых требований. Если проверенный состав не готов, перечисли то, что удалось подобрать или проверить, и задай конкретное уточнение. Не обещай последующих действий."
	usedTools := 0
	for round := 0; round < 3 && usedTools < maxToolCalls; round++ {
		answer, err := p.complete(ctx, messages, catalogTools)
		var status upstreamStatus
		if round == 0 && errors.As(err, &status) && (status == 400 || status == 422 || status == 501) {
			// Some OpenAI-compatible endpoints accept text but reject function declarations.
			return p.catalogText(ctx, append(messages, chatMessage{Role: "user", Content: finalInstruction}))
		}
		if err != nil {
			return "", err
		}
		if len(answer.ToolCalls) == 0 {
			if strings.TrimSpace(answer.Content) != "" {
				return answer.Content, nil
			}
			break
		}
		if len(answer.ToolCalls) > maxToolCalls-usedTools {
			break
		}
		messages = append(messages, answer)
		for _, call := range answer.ToolCalls {
			if call.ID == "" || call.Type != "function" {
				return "", errors.New("invalid catalog tool call")
			}
			result, err := json.Marshal(catalog.call(call))
			if err != nil {
				return "", err
			}
			messages = append(messages, chatMessage{Role: "tool", ToolCallID: call.ID, Content: string(result)})
			usedTools++
		}
	}
	return p.catalogText(ctx, append(messages, chatMessage{Role: "user", Content: finalInstruction}))
}

func (p provider) catalogText(ctx stdcontext.Context, messages []chatMessage) (string, error) {
	answer, err := p.complete(ctx, messages, nil)
	if err != nil {
		return "", err
	}
	if len(answer.ToolCalls) != 0 || strings.TrimSpace(answer.Content) == "" {
		return "", errors.New("provider did not return final catalog text")
	}
	return answer.Content, nil
}
