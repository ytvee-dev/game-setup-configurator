# Параллельная работа

**Статус** Утверждено · **Обновлено** 2026-12-17

В проекте одновременно работает один пишущий агент. Читающие сессии могут проверять результат параллельно. Пишущий агент занимает одну задачу атомарной заявкой через `dispatch claim` из Wiki и сохраняет свой ID сессии, ключ, ветку, пути и исходный SHA в Issue. Перед правками сверяет заявку и состояние рабочего дерева.

Используй `dispatch inspect` для проверки занятости, `dispatch heartbeat` для продления заявки и `dispatch release` после сдачи, блокировки или передачи. При потере заявки останови запись и сверяй фактическое состояние. Перед передачей укажи текущий SHA, оставшиеся проверки и условия продолжения. [Команды и порядок](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/11-development-workflow/automation.md).

---

[Фрагмент WebDev Agent Kit 1.10.0 с адаптацией для GSC](https://github.com/ytvee-dev/webdev-agent-kit/blob/v1.10.0/common/worktree-parallelism-rules.md) · [Лицензия](../../licenses/webdev-agent-kit.txt)
