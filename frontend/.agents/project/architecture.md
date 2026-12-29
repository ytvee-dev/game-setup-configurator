# Архитектура FE

**Статус** Утверждено · **Обновлено** 2026-12-17

## Зависимости

Страницы собирают функции из src/features. Компонент передаёт намерение, API-клиент сериализует Context, только сервер формирует Build. Изолировать представление от транспорта. Один владелец запроса, один источник данных. Не хранить отдельно вычисленные статусы, цены или вторую копию активной сборки. Состояние фильтра и фокус принадлежат диалогу.

## Переходы

Сессия объединяет IndexedDB, требования и assistant-ui LocalRuntime. Сверить requestId, sessionId, revision и catalogVersion до применения результата. Записать новое состояние одной транзакцией. При 409 `catalog_changed` обновить срез и выполнить preview с новым requestId. Изменившуюся цену должен подтвердить пользователь перед сохранением. При 409 `idempotency_conflict` завершить текущую попытку и сохранить ввод. Новую смету сохранять только отдельным действием пользователя после preview с новым requestId и подтверждения изменившейся цены. Для нового сохранения использовать свой новый requestId. Для [чата](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/README.md#chat) progress ничего не записывает, final принимается один раз. После сброса старые ответы отбрасываются.

При недоступном чате сохраняются конфигуратор, проверка, цена и передача сметы. Имя и ключ модели не попадают в клиент. Для QR использовать выданный URL без реконструкции срока. Чтение чужой сметы не перезаписывает свою сессию.

## UI и приёмка

Демо задаёт композицию. Применять утверждённые изменения согласно [маршрутам](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/05-ux-ui/user-flows/README.md). Проверять контраст, управление клавиатурой, возврат фокуса, подписи, пустую выдачу, ошибки, загрузку и мобильный ввод. Для отзывов и поиска нужны разные диалоги.

## Допустимые зависимости и точки подключения

| Владелец | Получает и отдаёт | Когда проверять |
| --- | --- | --- |
| src/app/ | Композиция, шапка и общие маршруты. Встраивает функции и передаёт им состояние сессии | M01 задаёт отдельные chat-route.tsx, configurator-route.tsx, quote-view.tsx и header/. Прямой вход и переход назад |
| src/features/catalog/ и part-picker/ | Локальные фильтры и результаты. Оформляют действие через src/api/ | [Каталог](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/examples/README.md#catalog) без выбранной позиции, [поиск](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/examples/README.md#configurator) с учётом сборки |
| src/features/build/, compatibility/, connectivity/ и budget/ | Читают полученный Build и отправляют намерение. Ресурсы и суммы принадлежат серверу | При `catalog_changed` и восстановлении применять [preview](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/examples/README.md#preview) |
| src/features/chat/ | Runtime читает [поток](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/examples/README.md#chat), UI отображает факты и варианты. Альтернативы ждут выбора | Проверить неполную строку, отмену, смену сессии и повтор |
| src/features/share/, quote/ и feedback/ | [Смета](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/examples/README.md#quotes) только для просмотра и отдельное [обращение](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/examples/README.md#feedback) | На странице сметы запретить передачу адреса внешним ресурсам ещё до загрузки изображений |

Направление вызовов — от app к функциям, от функций к сессии и API. Общие типы транспорта не импортируют представление. API не изменяет IndexedDB. Соседняя функция получает публичный результат или обработчик из композиции без доступа к приватному состоянию другого экрана. При ошибке сохранить последний принятый состав и показать доступный повтор. Структура целевая, проверяй реальные пути по Issue.

---

[Основная схема](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/02-system-design/high-level-design.md) · [Решения](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/decisions/README.md) · [API](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/README.md)
