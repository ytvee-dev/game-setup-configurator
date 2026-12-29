# Gaming Setup Configurator · Backend

**Статус** Утверждено · **Обновлено** 2026-12-18

Сервис приложения «Сборка». Сервер рассчитывает ручную сборку, обслуживает каталог и отдельный API чата. Публичный маршрут получения сметы отсутствует. Две команды импорта запускаются отдельно.

## Локальный запуск

Установите Go 1.27.5 и проверьте его доступность командой `go version`. Из корня монорепозитория в PowerShell перейдите в каталог `backend/` и запустите сервер. Go загрузит зависимости при первом запуске.

```powershell
Set-Location backend
go run ./cmd/server serve --dir=./pb_data --http=127.0.0.1:8090 --origins=http://127.0.0.1:5173,http://localhost:5173
```

PocketBase применяет миграции до начала приёма запросов. Данные остаются в `backend/pb_data/`. Для отдельной тестовой базы передайте `--dir` с другим путём. Готовность локального сервера можно проверить через `GET http://127.0.0.1:8090/api/health`.

Публичный `GET /api/pilot/catalog` без категории возвращает версию и время опубликованного среза, 11 категорий в порядке конфигуратора и список городов. Пока среза нет, сервер отвечает `503 catalog_unavailable`, и запрос можно повторить. Тестовые города загружаются только в отдельную БД при проверке. Выдача моделей по категории и публикация данных импорта входят в M02.

Служебный `GET /api/internal/health` принимает `Authorization: Bearer <токен>` и возвращает `204`. Установите `GSC_SERVICE_TOKEN` в окружении процесса перед запуском. Без заданного токена служебный маршрут отклоняет запросы. Токен используется только для служебной группы.

Для входа в панель PocketBase по адресу `http://127.0.0.1:8090/_/` создайте оператора в той же базе из `backend/` командой `go run ./cmd/server superuser create <email> <password> --dir=./pb_data`. При запуске с `--dir` укажите тот же путь и при создании оператора.

## Разработка

1. Выбрать задачу из [Issues монорепозитория](https://github.com/ytvee-dev/game-setup-configurator/issues).
2. Прочитать [AGENTS.md](AGENTS.md), [границы модулей](.agents/project/architecture.md) и источники своей задачи.
3. Сверить [профиль проверки](.agents/project/verification-profile.md) и [процесс Spec Kit](../specs/README.md).

---

[Wiki проекта](https://github.com/ytvee-dev/game-setup-configurator/wiki/Home) · [Продуктовая спецификация](https://github.com/ytvee-dev/game-setup-configurator/wiki/03-requirements-technical-specification) · [Конституция Spec Kit](../.specify/memory/constitution.md)
