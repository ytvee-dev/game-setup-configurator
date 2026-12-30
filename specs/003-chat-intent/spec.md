# Намерение пользователя в чате сборки ПК

[Issue №4](https://github.com/ytvee-dev/game-setup-configurator/issues/4) · база `e6d1e2b` · Wiki `fbe61653355a966bab4519ac90a315edae404ec1`, [GSC-01 и GSC-L01](https://github.com/ytvee-dev/game-setup-configurator/wiki/03-requirements-technical-specification#gsc-01), [Границы чата](https://github.com/ytvee-dev/game-setup-configurator/wiki/01-product-product-definition-mvp-scope#чат), [Ревизия и поток](https://github.com/ytvee-dev/game-setup-configurator/wiki/07-api-contracts#revision).

В указанной ревизии Wiki описан прежний клиент с отключённой отправкой. Проверка следует критериям Issue и текущему коду после PR №20, где отправка работает.

- AC-1. После подбора посторонняя или неясная реплика получает ответ о границах или уточнение. Финал сохраняет исходные строки и требования, включая бюджет, и не содержит вариантов. Прежняя рекомендация ассистента не становится требованием пользователя.
- AC-2. Явная просьба о замене получает проверенный предпросмотр. Состав меняется после подтверждения пользователем. Явные запросы на сборку продолжают работать, включая существующий резервный подбор.
- AC-3. После сброса новый запрос получает новый ID сессии, пустую историю, состав и требования. Жирные выделения в ответе отображаются безопасно на мобильной и настольной ширине. Это регрессии [№5](https://github.com/ytvee-dev/game-setup-configurator/issues/5) и [№6](https://github.com/ytvee-dev/game-setup-configurator/issues/6).
