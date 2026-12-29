# Проверка пилота · Вход в Wiki

Проверено из корня worktree в Windows PowerShell. База внедрения — `c9ddf0d0e0ae5a0ed9033d8176bb26ffb73cab49`.

| Критерий | Команда | Результат |
| --- | --- | --- |
| AC-01 | `git show 5d760da00aab8d916f62e1d63a9831525a8535df -- README.md` | Код 0. Исходный коммит добавляет ссылку на Wiki проекта. |
| AC-01 | `git show c9ddf0d0e0ae5a0ed9033d8176bb26ffb73cab49:README.md` | Код 0. На базе внедрения ссылка ведёт на `https://github.com/ytvee-dev/game-setup-configurator/wiki`. |
| AC-02 | `gh api repos/ytvee-dev/game-setup-configurator --jq '[.private,.has_wiki]'` | Код 0. Результат `[false,true]` подтверждает, что Wiki включена. Репозиторий на момент проверки публичный. |
| AC-02 | `git ls-remote https://github.com/ytvee-dev/game-setup-configurator.wiki.git HEAD` | Код 0. HEAD Wiki — `ca4b13d305ef2dec954566090ed492c0ff2d05d0`. |

Для проверки маршрута Spec Kit с `SPECIFY_FEATURE_DIRECTORY=specs/001-wiki-entrypoint` выполнены команды из корня:

```powershell
$env:SPECIFY_FEATURE_DIRECTORY = 'specs/001-wiki-entrypoint'
python -B .specify/scripts/python/resolve_template.py spec-template --json
python -B .specify/scripts/python/setup_plan.py --json
python -B .specify/scripts/python/setup_tasks.py --json
python -B .specify/scripts/python/check_prerequisites.py --json --require-tasks --include-tasks
uvx --from specify-cli==1.5.1 specify integration status
```

Команды завершились с кодом 0. Разрешены шаблоны, проверены наличие плана и задач и состояние интеграции Codex. На подготовленном пилоте `setup_plan.py` сохранил существующий план и сообщил `Plan already exists at <path>, skipping template copy`. Создание плана проверено отдельно в свежем checkout с `core.autocrlf=true`: для временного каталога `specs/smoke-plan` со стартовым `spec.md` та же команда вернула код 0 и создала `plan.md`. Пилот ретроспективный, поэтому шаг реализации ссылается на существующий коммит. Проверка охватывает входную точку. Полный аудит переноса Wiki и сборки приложений не выполнялись.