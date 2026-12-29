# Стоимость завершения · GSC-006-FE-T005

`CompletionComparison` в `completion-comparison.tsx` отображает варианты в переданном порядке. Передайте по одному элементу на SKU для одного набора требований и одного среза каталога. `priceKzt` — отдельная цена детали. Данные `completion` берутся из расчёта именно для этого SKU. Если расчёт недоступен, опустите `completion` или передайте `null`. Компонент показывает известную цену детали и состояние расчёта. Ноль выводится как 0 ₸, денежное поле с `null` отображается как неизвестное.

FE T006 подключает компонент к результату BE T004 и проверяет замену и ручной путь. При обновлении контекста передаётся новый список. Выбор кандидата, расчёт цен и сортировка принадлежат вызывающей стороне.

[Задача FE](https://github.com/ytvee-dev/gaming-setup-configurator-frontend/issues/10) · [Пример ответа](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/07-api-contracts/examples/README.md#configurator) · [Приёмка M06](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/main/specs/006-budget-selection/quickstart.md)
