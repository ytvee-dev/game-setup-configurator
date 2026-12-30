# Вход наблюдений охлаждения для №26

[Refs #3](https://github.com/ytvee-dev/game-setup-configurator/issues/3) · [Refs #26](https://github.com/ytvee-dev/game-setup-configurator/issues/26). Граница — 20 СВО и кулеров из проверенной выборки QA.

- Запросить каждую карточку БВ и зафиксировать исход, время, URL, хеш снимка и все вхождения характеристик.
- Восстановить 155 именованных полей по ключам. Сохранить запятые, дробные значения, повторы и пустые значения. Расходящиеся повторы выделить для проверки.
- Передать свежие наблюдения и результаты проверки производителя в №26. Наблюдение не меняет допуск, паспорт, активный указатель или цены рабочего среза.

Действуют [ТЗ проекта](https://github.com/ytvee-dev/game-setup-configurator/wiki/03-requirements-technical-specification), [правила обхода и аудита](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/6158a97d6a5bec338116e5a17873fc7330bdfaa9/04-domain/data-sources/import.md), [матрица Q-06](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/98059e7dd19e3df9cfa6e9c85cd9fae6a28934b4/04-domain/specifications/catalog-admission.md) и [D-51](https://github.com/ytvee-dev/gaming-setup-configurator-wiki/blob/6158a97d6a5bec338116e5a17873fc7330bdfaa9/decisions/decision-log.md#d-51). Для охлаждения проверяются точное исполнение, применимая ревизия, тип, сокеты, комплект крепежа и геометрия. Первый утверждённый проход охватывает GPU, ОЗУ и CPU.
