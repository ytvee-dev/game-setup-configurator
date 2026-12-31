import { ArrowLeftRight, Cpu, MessageCircle, Minus, Plus, Trash2 } from "lucide-react";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { ConfiguratorError, requestBuild, type ConfiguratorAction, type ConfiguratorBuild } from "../api/configurator";
import { ProductSpecs, productName } from "../features/catalog/product-card";
import { CompatibilityPanel } from "../features/compatibility/compatibility-panel";
import { PartPicker, type PartChoice } from "../features/part-picker/part-picker";
import type { ConsultationSession } from "../session/session";
import type { Consultation } from "../session/types";

const categories = [
  { id: "gpu", name: "Видеокарта", starter: true, repeat: false },
  { id: "memory", name: "Оперативная память", starter: true, repeat: true },
  { id: "cpu", name: "Процессор", starter: true, repeat: false },
  { id: "motherboard", name: "Материнская плата", starter: false, repeat: false },
  { id: "cooling", name: "Охлаждение процессора", starter: false, repeat: false },
  { id: "storage", name: "Накопители", starter: false, repeat: true },
  { id: "case", name: "Корпус", starter: false, repeat: false },
  { id: "psu", name: "Блок питания", starter: false, repeat: false },
  { id: "sound", name: "Звуковая карта", starter: false, repeat: false },
  { id: "accessories", name: "Дополнительные детали", starter: false, repeat: true },
  { id: "peripherals", name: "Периферия", starter: false, repeat: true },
];
const priceFormat = new Intl.NumberFormat("ru-KZ");

function pricePending(product: ConfiguratorBuild["lines"][number]["product"]) {
  return product?.priceKzt === null &&
    (product.availability === "local" || product.availability === "delivery" || product.availability === "national");
}

type ConfiguratorRouteProps = {
  consultation: Consultation;
  session: ConsultationSession;
};

export function ConfiguratorRoute({ consultation, session }: ConfiguratorRouteProps) {
  const confirmed = useRef<Consultation | null>(null);
  const acceptingPreview = useRef(false);
  const actionRequest = useRef<string | null>(null);
  const [build, setBuild] = useState<ConfiguratorBuild>();
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [changing, setChanging] = useState(false);
  const [refresh, setRefresh] = useState(0);

  useEffect(() => () => {
    if (actionRequest.current) session.cancel(actionRequest.current);
  }, [session]);

  useEffect(() => {
    if (changing || acceptingPreview.current || confirmed.current === consultation) return;
    const { context, signal } = session.begin("restore");
    setLoading(true);

    async function preview() {
      try {
        const result = await requestBuild(context, signal);
        if (signal.aborted) return;
        acceptingPreview.current = true;
        try {
          if (await session.accept(result, result.build)) {
            confirmed.current = session.getSnapshot().consultation;
            setBuild(result.build);
          } else if (session.getSnapshot().consultation !== consultation) {
            setRefresh((attempt) => attempt + 1);
          }
        } finally {
          acceptingPreview.current = false;
        }
      } catch (failure) {
        if (!signal.aborted) {
          setError(failure instanceof Error ? failure.message : "Не удалось проверить сборку.");
        }
      } finally {
        if (!signal.aborted) setLoading(false);
        session.cancel(context.requestId);
      }
    }

    void preview();
    return () => session.cancel(context.requestId);
  }, [changing, consultation, refresh, session]);

  async function change(action: ConfiguratorAction) {
    const current = session.getSnapshot().consultation;
    if (actionRequest.current || loading || current !== consultation) return;
    if (confirmed.current !== current) return;
    const { context, signal } = session.begin("change");
    actionRequest.current = context.requestId;
    setError("");
    setChanging(true);
    try {
      const result = await requestBuild(context, signal, action);
      if (await session.accept(result, result.build)) {
        confirmed.current = session.getSnapshot().consultation;
        setBuild(result.build);
      }
    } catch (failure) {
      if (!signal.aborted) {
        if (failure instanceof ConfiguratorError && failure.code === "catalog_changed") {
          confirmed.current = null;
          setError("Каталог изменился. Проверьте обновлённую цену и выберите товар снова.");
          setRefresh((attempt) => attempt + 1);
        } else {
          setError(failure instanceof Error ? failure.message : "Не удалось изменить сборку.");
        }
      }
    } finally {
      const cancelled = signal.aborted;
      session.cancel(context.requestId);
      actionRequest.current = null;
      if (!cancelled || session.getSnapshot().consultation !== consultation) setChanging(false);
    }
  }

  const currentBuild = confirmed.current === consultation ? build : undefined;
  const lines = currentBuild?.lines ?? consultation.lines.map((line) => ({ ...line, product: null }));
  const locked = loading || changing || confirmed.current !== consultation;
  const hasStarter = categories.filter(({ starter }) => starter)
    .every(({ id }) => lines.some(({ product }) => product?.category === id));

  const memorySlots = currentBuild?.checks.find(
    ({ ruleId, state }) => (ruleId === "34.2" || ruleId === "34.2A") && state !== "not_applicable",
  )?.resources.find(({ id }) => id === "dimmSlots");
  const budget = consultation.needs.budgetKzt;
  const subtotal = currentBuild?.knownTotalKzt;
  const completePrice = currentBuild?.incompletePrice === false;
  const excess = currentBuild?.overBudgetKzt ?? 0;
  const overBudget = excess > 0 && (
    <p className="config-warning">Превышение бюджета на {priceFormat.format(excess)} ₸</p>
  );
  const power = currentBuild?.recommendations.find(({ ruleId }) => ruleId === "power");
  const powerWarning = currentBuild?.recommendations.find(({ ruleId }) => ruleId === "power-warning");
  const speed = currentBuild?.recommendations.find(({ ruleId }) => ruleId === "memory-speed");

  function updateBudget(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const value = new FormData(event.currentTarget).get("budgetKzt");
    if (typeof value !== "string") return;
    const digits = value.replace(/\s/g, "");
    const budgetKzt = digits === "" ? null : /^\d+$/.test(digits) ? Number(digits) : NaN;
    if (budgetKzt !== null && (!Number.isSafeInteger(budgetKzt) || budgetKzt < 0)) {
      setError("Укажите бюджет целым числом в тенге.");
      return;
    }
    if (budgetKzt === consultation.needs.budgetKzt) return;
    void change({ type: "setNeeds", needs: { ...consultation.needs, budgetKzt } });
  }

  function choose({ action, sku, owned }: PartChoice) {
    if (action.type === "replace") {
      const line = lines.find(({ lineId }) => lineId === action.lineId);
      if (!line || line.owned !== owned) {
        setError("При замене сохраните признак «Уже есть». Его можно изменить в строке сборки.");
        return;
      }
      void change({ ...action, sku });
      return;
    }
    void change({ type: "add", sku, quantity: 1, owned });
  }

  return (
    <main className="configurator-route" tabIndex={-1}>
      <div className="config-title">
        <Cpu size={26} aria-hidden="true" />
        <h1>Конфигуратор ПК</h1>
      </div>
      <div className="config-start">
        <section className="config-surface" aria-busy={loading || changing}>
          <h2>Комплектующие</h2>
          <fieldset disabled={locked}>
            <form className="budget-form" onSubmit={updateBudget}>
              <label>
                Бюджет, ₸
                <input
                  className="component-action"
                  key={consultation.sessionId + ":" + budget}
                  type="text"
                  inputMode="numeric"
                  name="budgetKzt"
                  defaultValue={budget == null ? "" : priceFormat.format(budget)}
                  onBlur={(event) => {
                    const input = event.currentTarget;
                    const digits = input.value.replace(/\s/g, "");
                    if (/^\d+$/.test(digits) && Number.isSafeInteger(Number(digits))) {
                      input.value = priceFormat.format(Number(digits));
                    }
                  }}
                />
              </label>
              <button className="component-action" type="submit">Применить бюджет</button>
            </form>
            {overBudget}
          </fieldset>
          {error && <p role="alert">{error}</p>}
          {!loading && !changing && confirmed.current !== consultation && (
            <button type="button" className="component-action" onClick={() => {
              setError("");
              setRefresh((attempt) => attempt + 1);
            }}>Повторить проверку</button>
          )}
          <ul className="component-list">
            {categories.map(({ id, name, starter, repeat }) => {
              const selected = lines.filter(({ product }) => product?.category === id);
              const canSelect = starter || hasStarter;
              if (!canSelect && selected.length === 0) return null;
              const empty = selected.length === 0;
              const addLabel = empty ? "Выбрать" : "Добавить ещё";
              function replacement(line: typeof selected[number]) {
                const unavailable = !line.owned && !pricePending(line.product) &&
                  (!line.product?.priceKzt || line.product.availability === "unavailable");
                const label = unavailable ? "Подобрать аналог" : "Заменить";
                return canSelect && (
                  <PartPicker
                    key={line.lineId + ":" + consultation.revision}
                    action={{ type: "replace", lineId: line.lineId, owned: line.owned }}
                    category={id} categoryName={name} cityId={consultation.cityId}
                    catalogVersion={consultation.catalogVersion} onChoose={choose}
                    trigger={
                      <button className="component-action" type="button" disabled={locked}
                        aria-label={label + ": " + (line.product?.title ?? line.sku)}>
                        <ArrowLeftRight size={16} aria-hidden="true" />{label}
                      </button>
                    }
                  />
                );
              }
              return (
                <li key={id} className="component-group">
                  <div className={"component-row" + (empty ? " empty-slot" : "")}>
                    <h3 className="component-name">{name}</h3>
                    {canSelect && (empty || repeat) && (
                      <PartPicker
                        key={consultation.sessionId + ":" + consultation.revision}
                        action={{ type: "add" }}
                        category={id} categoryName={name} cityId={consultation.cityId}
                        catalogVersion={consultation.catalogVersion} onChoose={choose}
                        trigger={
                          <button className="component-action" type="button" disabled={locked}
                            aria-label={addLabel + ": " + name}>
                            <Plus size={17} aria-hidden="true" />{addLabel}
                          </button>
                        }
                      />
                    )}
                  </div>
                  {id === "memory" && memorySlots?.required != null && (
                    <p className={memorySlots.available != null && memorySlots.required > memorySlots.available ? "config-warning" : "config-note"}>
                      Занято слотов ОЗУ: {memorySlots.required}{memorySlots.available != null && " из " + memorySlots.available}
                    </p>
                  )}
                  {id === "psu" && powerWarning && <p className="config-warning">{powerWarning.text}</p>}
                  {id === "memory" && speed && <p className="config-warning">{speed.text}</p>}
                  {!empty && (
                    <ul>
                      {selected.map((line) => {
                        const { lineId, product, sku, quantity, owned } = line;
                        const rowPrice = product?.priceKzt && product.availability !== "unavailable"
                          ? priceFormat.format(product.priceKzt * quantity) + " ₸" : null;
                        const pending = pricePending(product);
                        const unavailable = rowPrice === null && !pending;
                        const title = productName(product?.title ?? sku);
                        return (
                          <li key={lineId} className="selected-part" id={`part-${lineId}`} tabIndex={-1}>
                            <div className="part-info">
                              <strong>{title}</strong>
                              <p className="config-note">{owned ? "0 ₸ (уже есть)" : pending ? "Цена уточняется" : unavailable
                                ? "Нет в продаже или цена не подтверждена"
                                : rowPrice +
                                  (product?.estimateOnly ? " · Ориентировочная цена" : "")}</p>
                              {owned && unavailable && <p className="config-note">Недоступно для покупки</p>}
                              {!canSelect && !owned && unavailable && (
                                <p className="config-note">Для подбора аналога выберите видеокарту, память и процессор.</p>
                              )}
                              {product?.reviewRequired && <p className="config-note">Характеристики требуют сверки</p>}
                              {product?.specs && Object.keys(product.specs).length ? <ProductSpecs specs={product.specs} /> :
                                <p className="config-note">Характеристики производителя пока недоступны</p>}
                            </div>
                            <div className="component-row">
                              {repeat && (
                                <div className="quantity" role="group" aria-label={"Количество: " + title}>
                                  <button type="button" disabled={locked || quantity <= 1} aria-label="Уменьшить количество"
                                    onClick={() => void change({ type: "setQuantity", lineId, quantity: quantity - 1 })}>
                                    <Minus size={17} aria-hidden="true" />
                                  </button>
                                  <output>{quantity}</output>
                                  <button type="button" disabled={locked || !canSelect || (!owned && unavailable) || quantity >= Number.MAX_SAFE_INTEGER}
                                    aria-label="Увеличить количество"
                                    onClick={() => void change({ type: "setQuantity", lineId, quantity: quantity + 1 })}>
                                    <Plus size={17} aria-hidden="true" />
                                  </button>
                                </div>
                              )}
                              <label className="owned">
                                <input type="checkbox" checked={owned}
                                  disabled={locked || (owned ? unavailable : !product?.canMarkOwned)}
                                  onChange={(event) => void change({ type: "setOwned", lineId, owned: event.currentTarget.checked })}
                                />
                                Уже есть
                              </label>
                              <div className="part-actions">
                                {replacement(line)}
                                <button className="component-action remove-part" type="button" disabled={locked}
                                  aria-label={"Удалить: " + title} onClick={() => void change({ type: "remove", lineId })}>
                                  <Trash2 size={16} aria-hidden="true" />Удалить
                                </button>
                              </div>
                            </div>
                          </li>
                        );
                      })}
                    </ul>
                  )}
                </li>
              );
            })}
            {lines.filter(({ product }) => product === null).map(({ lineId, sku }) => (
              <li className="component-row" key={lineId} id={`part-${lineId}`} tabIndex={-1}>
                <span className="component-name">{sku}{currentBuild && " · Нет данных в каталоге"}</span>
                <button className="component-action" type="button" disabled={locked}
                  onClick={() => void change({ type: "remove", lineId })}
                ><Trash2 size={16} aria-hidden="true" />Удалить</button>
              </li>
            ))}
          </ul>
        </section>
        <section className="config-surface config-summary" aria-live="polite">
          <div>
            <h2>Ваша конфигурация</h2>
            <p className="config-total">
              {subtotal != null ? priceFormat.format(subtotal) + " ₸" : "—"}
            </p>
            {currentBuild && lines.length > 0 && (
              <p className="config-note">{currentBuild.completed ? "Состав заполнен" : "Состав не заполнен"}</p>
            )}
            {budget != null && (
              <div className="budget-status">
                <p>Бюджет {priceFormat.format(budget)} ₸</p>
                {completePrice && budget > 0 && subtotal != null && (
                  <progress aria-label="Расход бюджета" value={Math.min(budget, subtotal)} max={budget}
                    className={excess > 0 ? "over-budget" : undefined} />
                )}
                {overBudget}
              </div>
            )}
            {powerWarning && <p className="config-warning">{powerWarning.text}</p>}
            {power && <p className="power-estimate">{power.text}</p>}
            {currentBuild?.checks.filter(({ state }) => state === false).map(({ ruleId, reason }) => (
              <p key={ruleId} className="config-warning">{reason}</p>
            ))}
            {currentBuild?.incompletePrice && (
              <p className="config-note">
                Сумма неполная. Позиций без цены — {lines.filter(({ owned, product }) => !owned && (!product?.priceKzt || product.availability === "unavailable")).length}
              </p>
            )}
            {lines.some(({ owned, product }) => !owned && product?.estimateOnly) && (
              <p className="config-note">Ориентировочная стоимость по витринным ценам</p>
            )}
            {currentBuild && lines.length > 0 && (currentBuild.checks.length === 0 || lines.some(({ product }) => product?.estimateOnly)) && (
              <p className="config-note">Полная совместимость не проверена</p>
            )}
            {currentBuild && lines.length === 0 && <p className="config-note">Комплектующие ещё не выбраны</p>}
            {loading && <p className="config-note">Проверяем сборку…</p>}
          </div>
          <div className="consult-bar">
            <a href="/"><MessageCircle size={17} aria-hidden="true" />Перейти в чат</a>
          </div>
        </section>
      </div>
      {currentBuild && (
        <CompatibilityPanel
          checks={currentBuild.checks}
          recommendations={currentBuild.recommendations.filter((item) => item !== power && item !== speed && item !== powerWarning)}
          lines={lines.map(({ lineId, product, sku, quantity }) => ({
            lineId,
            anchorId: `part-${lineId}`,
            category: categories.find(({ id }) => id === product?.category)?.name,
            title: productName(product?.title ?? sku),
            quantity,
          }))}
        />
      )}
    </main>
  );
}
