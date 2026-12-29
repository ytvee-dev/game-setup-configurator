# Карта контекста FE

**Статус** Утверждено · **Обновлено** 2026-12-17

## Приоритетные документы

[Архитектура](architecture.md) · [Пути](ownership.md) · [Источники](wiki-references.md). Описана целевая структура. Наличие файлов проверяй в своей ветке.

## Точки входа

src/app/ и src/main.tsx · маршруты / и /configurator, режим /?quote=… в пределах сайта. При прямом входе проверить восстановление.

## Компоненты

src/features/ · welcome, catalog, part-picker, build, compatibility, budget, chat, share, quote, feedback. Изменение шапки или общих элементов требует регрессии обоих экранов.

## Оформление

Vite + React + TypeScript, Radix и shadcn/ui, Tailwind, Lucide. До вёрстки сверить [экраны](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/05-ux-ui/screens/README.md) и переходы.

## Состояние и данные

src/session/ владеет IndexedDB. src/api/ связывает серверные типы и ошибки. Меняя контекст или чат, читать [ревизии](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/README.md#revision).

## Проверка

Используй [профиль команд](verification-profile.md) и [роли](../roles/README.md).

---

[Адаптировано из WebDev Agent Kit 1.10.0](https://github.com/ytvee-dev/webdev-agent-kit/blob/v1.10.0/templates/context-index.md) · [Apache-2.0](../../licenses/webdev-agent-kit.txt)
