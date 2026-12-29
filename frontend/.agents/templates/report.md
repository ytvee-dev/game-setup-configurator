# Отчёт исполнителя

**Статус** Утверждено · **Обновлено** 2026-12-17

Оставить отчёт в Issue либо PR. Для каждого AC дать наблюдение, доказательство и точную версию. Отделить неисполненные проверки, причины и риски. Сохранить исходный набор критериев.

```text
Task packet path and hash:
Status: done | done-with-concerns | needs-context | blocked
Changed paths and base/head or working-tree snapshot:
AC IDs: observed result, evidence path, passed/failed/blocked:
Checks: command, exit status, covered state, evidence location:
Unrun or unavailable checks:
Attempts used and remaining shared budget:
Required concerns versus optional observations:
Exact missing fact or blocker, when present:
```

Если работа остановлена, указать принятый объём, следующий шаг, файлы, зависимости и необходимое решение. Ссылаться на доступное команде доказательство, а не на локальный путь другого агента.

## Как приложить результат

При обычной работе ID задачи и полный SHA Wiki заменяют хеш отдельного пакета. Для попыток без заданного лимита указать «не задан». Оформи передачу в Issue. После прямого push оставь отдельный отчёт в Issue. После слияния отчёт можно оставить в Issue или PR. Включить ключ GSC, AC, исходный SHA Wiki, полный SHA опубликованного кода, URL независимого ревью при обязательной проверке и отдельную строку `Проверка: pass <наблюдение>` только после успешной проверки основной ветки. При пропусках описать причину и влияние. Для сдачи использовать [автоматизацию](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/11-development-workflow/automation.md). Ветка и скриншот сами по себе не подтверждают интеграцию.

---

[Фрагмент WebDev Agent Kit 1.10.0 с адаптацией для GSC](https://github.com/ytvee-dev/webdev-agent-kit/blob/v1.10.0/templates/subagent-report.md) · [Лицензия](../../licenses/webdev-agent-kit.txt)
