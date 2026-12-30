# Независимая проверка

**Статус** Утверждено · **Обновлено** 2026-12-17

Обязательна для изменений контрактов, расчётов, доступа, миграций, безопасности и внешних интеграций. Проверяющий получает критерии, ссылки, diff и доказательства. Автор не подтверждает независимость собственной работы.

```text
read acceptance criteria
read diff or changed files
read verification evidence
classify pass, pass with concerns, or fail
separate required fixes from optional improvements
cite concrete evidence for blocking or high findings
avoid broad rewrite
avoid implementing fixes unless explicitly requested
preserve existing goal, criterion, slice, and finding identifiers
report remaining work without adding or renumbering plan slices
```

Критичный дефект или существенный риск блокирует приёмку. Приложить сценарий воспроизведения и файл. После исправлений повторить независимую проверку нового SHA. При отсутствии независимого проверяющего указать self-review и запросить проверку.

## Доказательство для сдачи

Сверить требования Issue и фактический риск. Для рискованной задачи получить независимый комментарий по точному полному SHA в Issue или PR. Для готового внутреннего PR в main получить независимый комментарий по SHA головы PR до слияния. Перед передачей PR выполнить самопроверку. Запись результата описана в [Spec Kit](../../specs/README.md).

Независимую проверку проводит отдельная сессия без истории реализации. При общей учётной записи различать ID сессий. В комментарии указать стабильный ID задачи и наблюдения. Успешную проверку оформить отдельной строкой `Ревью: pass <ID-проверяющего> <полный-SHA> <наблюдение>`. Проверяющий работает на чтение. Исправления вносит текущий пишущий агент.

---

[Фрагмент WebDev Agent Kit 1.10.0 с адаптацией для GSC](https://github.com/ytvee-dev/webdev-agent-kit/blob/v1.10.0/common/independent-review-rules.md) · [Лицензия](../../frontend/licenses/webdev-agent-kit.txt)
