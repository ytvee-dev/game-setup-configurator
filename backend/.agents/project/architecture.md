# Архитектура BE

**Статус** Утверждено · **Обновлено** 2026-12-17

## Граница системы

Один модульный сервер Go с PocketBase и SQLite. HTTP-слой проверяет форму и доступ, прикладной модуль координирует операции. Домен получает типизированные входы и возвращает проверяемый результат без сетевых запросов или указаний модели. Миграции и ручные правки проверять на чистой базе и предыдущей версии.

## Каталог и расчёт

Сборщики на Colly — две независимые команды. Использовать [служебный контракт](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/README.md#import) с контролем повторов. Закрытые записи, одна активная версия, короткая транзакция публикации. Документы, цены и остатки загружать вне транзакции. При сбое сохранить последний успешный срез.

Сборка связывает строки и потребляемые ресурсы. Ручной конфликт разрешён. Выдача агента проходит обязательные проверки сервера. Для одного входа поиск, preview и подбор возвращают одинаковую диагностику. Не исполнять JS из источника в сервере. [Правила и уточнения](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/04-domain/compatibility/README.md) определяют применимость.

## Границы доверия

Сервер Eino валидирует каждое действие. Три профиля только на сервере. Чат не записывает снимки и не изменяет каталог. Источники тестов отделены от технических рекомендаций. При повторе действия проверить requestId, исходный состав и версию. Не отдавать служебные поля, личные данные и секреты. Закрыть административный доступ, проверить подпись сметы до чтения.

## Модули и разрешённые связи

| Область | Вход → результат | Передача |
| --- | --- | --- |
| cmd/server/ и internal/app/ | Составляют сервер и внедряют адаптеры. Регистрируют закрытые и публичные маршруты раздельно | Только интегратор меняет общий запуск, маршруты и порядок миграций |
| internal/httpapi/ | Транспорт → проверенная операция → сериализация результата | Контролировать типы, ревизию и ошибки [каталога](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/examples/README.md#catalog) и [изменений](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/examples/README.md#configurator) |
| internal/catalog/, internal/import/ и internal/jobs/ | Собрать [пакеты](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/examples/README.md#import) от двух команд, проверить источник, передать опубликованный срез | Data сохраняет оригиналы. Только сервер активирует срез. При откате сохранять ссылки на исходные записи |
| internal/build/, internal/compat/ и internal/recommend/ | Инварианты строк → общие ресурсы → цена завершения. Для [preview](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/examples/README.md#preview) использовать тот же расчёт | Domain передаёт причины и условия. Не обращаться из расчёта к PocketBase, HTTP или модели |
| internal/agent/ и internal/benchmarks/ | Контекст и [разрешённые измерения](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/examples/README.md#benchmarks) → проверяемое действие → [NDJSON](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/examples/README.md#chat) | AI передаёт клиенту только подтверждённые данные. Отменять работу при разрыве |
| internal/quotes/ и internal/operations/ | [Снимки](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/examples/README.md#quotes) и [обращения](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/examples/README.md#feedback) отдельно от консультации | Закрыть служебные коллекции. Проверить повтор до повторной записи, срок и восстановление |

Транспорт вызывает прикладную операцию. Та вызывает домен на конкретном срезе и обращается к внешнему хранилищу через адаптер. Домен не импортирует транспорт, инструменты LLM и сборщики. Публичные операции не запускают импорт. При изменении общих типов сначала обновить Wiki и примеры, затем согласовать порядок серверной и клиентской поставки. Целевые пути из Issue уточняются при первой реализации.

---

[Основная схема](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/02-system-design/high-level-design.md) · [Решения](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/decisions/README.md) · [API](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/README.md)
