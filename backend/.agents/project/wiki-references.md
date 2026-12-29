# Как восстановить контекст

**Статус** Утверждено · **Обновлено** 2026-12-17

Открой [карту GitHub](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/10-roadmap/tracker.md) и [спецификации](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/specs/README.md). Уточни SHA main через gh api repos/ytvee-dev/gaming-setup-configurator-wiki/commits/main --jq .sha и запиши его в стартовый комментарий. Для неизменяемой ссылки замени /blob/main/ в URL на /blob/полный-SHA/. При активном согласовании учитывай только подтверждённую версию.

Через GitHub прочитай свою историю и условные ссылки. Если рядом есть checkout вики, проверь origin и тот же SHA. Используй git show SHA:путь для чтения независимо от рабочей копии. При недоступности обоих источников для обязательного условия отметь блокировку, перечисли недостающие разделы и продолжи независимую работу. Не копируй всю вики и чаты в код.

- При изменении поведения сверить [ТЗ](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/03-requirements/technical-specification.md) и [решения](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/decisions/decision-log.md).
- Для технической границы открыть [контракты](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/README.md) и [архитектуру](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/06-architecture/README.md).
- Перед сдачей сверить [приёмку](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/09-testing/README.md) и изменения источников после стартового SHA. При смысловом изменении повторить проверки.

## Совместная работа

Взять общий набор из [контрольных примеров](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/examples/README.md). При несовместимой форме зафиксировать два примера и ID в Issue, передать архитектору. После согласования сначала изменить контракт, затем потребителей. Путь к локальной вики можно получить как соседний каталог gaming-setup-configurator-wiki. Переходы и сверку выполняй из чистого актуального main Wiki по [автоматизации](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/11-development-workflow/automation.md). Ссылка на исходное описание привязана к SHA, текущая метка и владелец читаются из GitHub.

---

[Политика](../AGENTS.md) · [Процесс](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/11-development-workflow/README.md)
