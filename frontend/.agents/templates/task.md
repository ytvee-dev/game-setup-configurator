# Пакет передачи задачи

**Статус** Утверждено · **Обновлено** 2026-12-17

Заполняй по Issue и плану. Сохраняй стабильный ID, ревизию и границы. Не передавай переписку. Пустое обязательное поле требует найти источник или отметить блокировку. Оригинальные имена полей оставлены для совместимости.

```text
Plan path and revision/hash:
Repository/worktree identity:
Slice ID and AC IDs (or exact criterion for compact work):
Outcome and explicit non-goals:
Owned paths:
Binding global constraints (exact values):
Consumes / produces (exact interfaces):
Decisive evidence and decision references:
Selected skill and required references:
Available tools and approved executor:
Verification command or observation and expected result:
Remaining shared attempts and escalation boundary:
Report path:
```

Под slice понимать одну Txxx, под plan — ссылку на постоянный plan.md с SHA Wiki. Рабочий план хранить в игнорируемом `.agents/project/runs/<key>/plan.md` и удалить после сдачи. В Issue записать стабильный ID, заявку пишущего агента, способ публикации, риск, требуемое ревью и следующий шаг.

## Заполнение для GSC

Источник пакета — один Issue, его строка Txxx и plan.md на зафиксированном SHA Wiki. Владелец — уникальный ID сессии из заявки. Указать ветку, пути, вход, выход и соответствующий ключ примера. Назвать интегратора, порядок слияния и условия остановки. Для задач без делегирования достаточно краткого плана в Issue. Если лимит попыток не назначен, записать «не задан». При отсутствии отдельного навыка указать локальную инструкцию. Вместо пути отчёта допускается URL Issue или PR. Не назначать себе новые разрешения.

---

[Фрагмент WebDev Agent Kit 1.10.0 с адаптацией для GSC](https://github.com/ytvee-dev/webdev-agent-kit/blob/v1.10.0/templates/subagent-task.md) · [Лицензия](../../licenses/webdev-agent-kit.txt)
