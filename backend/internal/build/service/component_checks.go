package service

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/core"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/compat/platform"
)

var (
	kitCount  = regexp.MustCompile("(?i)(?:^|[^a-z0-9])([0-9]{1,2}) *[×xх] *[0-9]+ *GB")
	kitSuffix = regexp.MustCompile("(?i)[0-9]+ *GB *[×xх] *([0-9]{1,2})(?:[^0-9]|$)")
	speed     = regexp.MustCompile("(?i)(?:^|[^0-9])([0-9]{3,5}) *[*]? *(?:MHz|MT/s|МГц|$)")
	watts     = regexp.MustCompile("(?i)^([0-9]{1,5}) *(?:W|Вт)$")
)

func number(pattern *regexp.Regexp, text string) int {
	if match := pattern.FindStringSubmatch(strings.TrimSpace(text)); match != nil {
		value, _ := strconv.Atoi(match[1])
		return value
	}
	return 0
}

func memoryInfo(line ResolvedLine) (int, int) {
	p := line.Product
	if p.ReviewRequired {
		return 0, 0
	}
	capacity := p.Specs["Capacity"]
	modules := number(kitCount, capacity)
	if modules == 0 {
		modules = number(kitSuffix, capacity)
	}
	if modules == 0 {
		modules = number(kitCount, p.Title)
	}
	if modules == 0 {
		modules = number(kitSuffix, p.Title)
	}
	if modules == 0 && capacity != "" && !strings.Contains(strings.ToLower(p.Title), "kit") && p.Specs["Multi-Channel Kit"] == "" {
		modules = 1
	}
	for _, key := range []string{"Frequency", "Speed", "Tested Speed (XMP)", "Tested Speed (EXPO)"} {
		if value := number(speed, p.Specs[key]); value > 0 {
			return modules, value
		}
	}
	if strings.Contains(strings.ToLower(p.Title), "mhz") || strings.Contains(strings.ToLower(p.Title), "мгц") {
		return modules, number(speed, p.Title)
	}
	return modules, 0
}

func power(line ResolvedLine, keys ...string) int {
	if line.Product != nil && !line.Product.ReviewRequired {
		for _, key := range keys {
			if n := number(watts, line.Product.Specs[key]); n > 0 {
				return n
			}
		}
	}
	return 0
}

func componentChecks(lines []ResolvedLine) ([]Check, []Recommendation) {
	var board, gpu, cpu, psu ResolvedLine
	var memoryIDs []string
	var slots int64
	var low, high int
	unknown := false
	for _, line := range lines {
		if line.Product == nil {
			continue
		}
		switch line.Product.Category {
		case "motherboard":
			board = line
		case "gpu":
			gpu = line
		case "cpu":
			cpu = line
		case "psu":
			psu = line
		case "memory":
			memoryIDs = append(memoryIDs, line.ID)
			modules, rate := memoryInfo(line)
			if modules == 0 || line.Quantity > (maxSafeInteger-slots)/int64(modules) {
				unknown = true
			} else {
				slots += int64(modules) * line.Quantity
			}
			if rate > 0 && (low == 0 || rate < low) {
				low = rate
			}
			high = max(high, rate)
		}
	}
	var checks []Check
	var advice []Recommendation
	if len(memoryIDs) > 0 {
		var available *float64
		var state any
		var reason, remedy *string
		if board.Product != nil && !board.Product.ReviewRequired {
			count, err := strconv.Atoi(board.Product.Specs["Memory Qty"])
			if err == nil && count > 0 {
				available = new(float64(count))
				memoryIDs = append(memoryIDs, board.ID)
				status, _, err := platform.Evaluate("34.2", core.Applicable, true, count, int(slots))
				if err == nil && status == core.Conflict {
					state = false
					reason = new(fmt.Sprintf("Нехватка слотов ОЗУ. Требуется как минимум %d, на плате доступно %d.", slots, count))
					remedy = new("Уменьшите количество модулей или выберите другую плату.")
				} else if err == nil && status == core.Pass && !unknown {
					state = true
				}
			}
		}
		used := new(float64(slots))
		if unknown {
			used = nil
			advice = append(advice, Recommendation{"34.2", "Число модулей в части комплектов неизвестно. Проверьте занятые слоты ОЗУ."})
		}
		checks = append(checks, Check{"34.2", memoryIDs, state, reason, remedy, []Resource{{"dimmSlots", used, available}}, []string{}})
		if low != high {
			advice = append(advice, Recommendation{"memory-speed", fmt.Sprintf("Разные частоты ОЗУ (%d–%d МГц). Общая скорость может снизиться до %d МГц или ниже. Проверьте совместимость профилей памяти.", low, high, low)})
		}
	}
	if cpu.Product != nil && gpu.Product != nil {
		processor := power(cpu, "Default TDP")
		graphics := power(gpu, "Graphics Card Power", "Power consumption")
		if processor == 0 || graphics == 0 {
			advice = append(advice, Recommendation{"power", "Недостаточно данных о потреблении процессора или видеокарты для оценки БП."})
		} else {
			// Include auxiliary loads, 25% headroom and the GPU maker's minimum.
			load := processor + graphics + 125
			target := max((load*5+3)/4, power(gpu, "Recommended System Power", "Recommended PSU"))
			text := fmt.Sprintf("Оценка нагрузки %d Вт (включая 125 Вт на остальные детали). Рекомендуемый БП от %d Вт с запасом 25%% и учетом требований видеокарты.", load, target)
			if psu.Product != nil {
				nominal := power(psu, "MAX. DC OUTPUT", "Total Output", "Power Watt")
				switch {
				case nominal == 0:
					text += " Мощность выбранного БП не подтверждена."
				case nominal < target:
					advice = append(advice, Recommendation{"power-warning", fmt.Sprintf("Мощность БП ниже рекомендуемой. Выбрано %d Вт, рекомендуется от %d Вт.", nominal, target)})
				}
			}
			advice = append(advice, Recommendation{"power", text})
		}
	}
	return checks, advice
}
