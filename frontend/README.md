# Gaming Setup Configurator · Frontend

**Статус** Утверждено · **Обновлено** 2026-12-18

Клиент приложения «Сборка» с каталогом и ручным конфигуратором.
Экран чата загружает список городов из локального API и позволяет ввести черновик.
В перенесённой версии кнопка «Отправить» отключена. Enter вставляет перенос строки
в черновик. Настройка провайдера на бэкенде сама по себе кнопку не включает.

## Локальный запуск

Из корня монорепозитория в PowerShell:

```powershell
cd frontend
npm ci
npm run dev
```

Откройте [чат](http://127.0.0.1:5173/) или [конфигуратор](http://127.0.0.1:5173/configurator).
Для проверки типов и сборки выполните `npm run build` из `frontend/`.

Клиент обращается по относительным путям `/api`. При разработке Vite проксирует их
на `http://127.0.0.1:8090`. Для другого локального адреса скопируйте `.env.example`
в `.env.local` и задайте `VITE_API_PROXY_TARGET`. Храните там только адрес без
учётных данных. После изменения перезапустите Vite.

Бэкенд запускается отдельно. См. [локальный запуск бэкенда](https://github.com/ytvee-dev/gaming-setup-configurator-backend#локальный-запуск).
Для проверки каталога нужна тестовая БД с опубликованным срезом.
API чата проверяется отдельно прямым запросом `POST /api/pilot/chat`.
Без настроенного LLM API возвращает резервный ответ. Такая проверка подтверждает
работу API отдельно от интерфейса отправки сообщений.

При размещении production-сборки проксируйте `/api` до бэкенда на том же origin.

## Разработка

1. Выбрать задачу из [Milestones](https://github.com/ytvee-dev/gaming-setup-configurator-frontend/milestones).
2. Прочитать [AGENTS.md](AGENTS.md), [границы модулей](.agents/project/architecture.md) и источники своей задачи.
3. Сверить [профиль проверки](.agents/project/verification-profile.md) и [процедуру сдачи](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/11-development-workflow/tracker.md).

---

[Продуктовая карта](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/10-roadmap/tracker.md) · [ТЗ](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/03-requirements/technical-specification.md)
