# Публичные характеристики охлаждения

Задача [#3](https://github.com/ytvee-dev/game-setup-configurator/issues/3), связанная проверка [#1](https://github.com/ytvee-dev/game-setup-configurator/issues/1). База — `e6d1e2b61fdd7cabe9786f49245110b57dd50369`.

Действующий контракт `GET /api/pilot/catalog` определяет `items[].specs` как необязательный объект строковых характеристик. [Тип ответа API](https://github.com/ytvee-dev/game-setup-configurator/blob/e6d1e2b61fdd7cabe9786f49245110b57dd50369/backend/internal/catalog/query/product.go#L8-L23) · [Тип клиента](https://github.com/ytvee-dev/game-setup-configurator/blob/e6d1e2b61fdd7cabe9786f49245110b57dd50369/frontend/src/api/catalog.ts#L5-L22).

Q-06 и D-51 определяют первый проход для видеокарт, ОЗУ и процессоров. Допуск требует доказанной идентичности точного исполнения и подтверждения обязательных полей. Производственный охват категории `cooling` и аудит полного ассортимента остаются отдельными незавершёнными задачами. [Q-06](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/6158a97d6a5bec338116e5a17873fc7330bdfaa9/00-project-memory/open-questions.md#q-06) · [D-51](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/6158a97d6a5bec338116e5a17873fc7330bdfaa9/decisions/decision-log.md#d-51) · [Методика аудита](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/6158a97d6a5bec338116e5a17873fc7330bdfaa9/04-domain/data-sources/import.md#first-import).

- Для допущенного товара категории `cooling` передать подтверждённые характеристики из паспорта в существующий объект `items[].specs`.
- Сокеты, разъёмы, напряжение и дробный поток сохраняются как целые строки под своими ключами.
- Состав ограничен техническими названиями из публичного пилота и значениями официального источника в принятом паспорте. Поля магазина, наименования вне списка, идентификаторы документов и метаданные исключены.
- Правила допуска, цены, формат ответа и порядок публикации версий сохраняются.
