# 011 · Приём обратной связи

[Issue #28](https://github.com/ytvee-dev/game-setup-configurator/issues/28) · База main `0fc7cad2aa11e69be7127dd6a333522ad5785bb0`.

[Wiki проекта, GSC-L03](https://github.com/ytvee-dev/game-setup-configurator/wiki/03-requirements-technical-specification#gsc-l03), ревизия `fbe61653355a966bab4519ac90a315edae404ec1`. Поля, приватность и повторы — [FR-13, FR-17 / M10](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/98059e7dd19e3df9cfa6e9c85cd9fae6a28934b4/specs/010-feedback-operations/spec.md) и [контракт Wiki](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/98059e7dd19e3df9cfa6e9c85cd9fae6a28934b4/07-api-contracts/README.md).

- **AC-1** Форма на главной и в конфигураторе отправляет оценку или сообщение об ошибке. Успех виден после записи, при сбое ввод остаётся доступным для повтора.
- **AC-2** Сервер проверяет типы, обязательные поля и пределы. Повтор с прежним телом возвращает тот же ID, изменение тела с тем же ключом получает 409.
- **AC-3** Запись содержит данные формы и метаданные приёма. Публичный доступ к записям закрыт. История чата и сведения о сессии не входят в контракт.
- **AC-4** При ограничении частоты или недоступности хранения ответ даёт возможность повторить отправку. Внешних уведомлений в сценарии нет.

Операторский процесс и сроки хранения остаются в Q-11 до пилота. Развёртывание вне задачи.
