# Карта контекста BE

**Статус** Утверждено · **Обновлено** 2026-12-17

## Приоритетные документы

[Архитектура](architecture.md) · [Пути](ownership.md) · [Источники](wiki-references.md). Описана целевая структура. Наличие файлов проверяй в своей ветке.

## Точки входа

cmd/server/ запускает Go и PocketBase. cmd/white-wind/ и cmd/manufacturers/ запускают отдельные импорты. Не обращаться к поставщику при выборе детали.

## Модули

internal/httpapi/ обслуживает /api/pilot, internal/build/ координирует действия, compat/ и recommend/ отвечают за расчёты. Для поиска и preview использовать одну версию.

## Данные

internal/catalog/ и internal/import/ · раздельные наблюдения, паспорт и предложение. migrations/ · версионирование. Уточнять [источник поля](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/04-domain/data-sources/source-priority.md).

## Интеграции

internal/agent/, benchmarks/, quotes/, jobs/ · при работе с внешним сервисом сверить разрешения, условия деградации и границы приватности.

## Проверка

Используй [профиль команд](verification-profile.md) и [роли](../roles/README.md).

---

[Адаптировано из WebDev Agent Kit 1.10.0](https://github.com/ytvee-dev/webdev-agent-kit/blob/v1.10.0/templates/context-index.md) · [Apache-2.0](../../licenses/webdev-agent-kit.txt)
