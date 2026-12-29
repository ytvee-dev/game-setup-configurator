import { Cpu, MessageCircle, Plus } from "lucide-react";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { ConfiguratorError, requestBuild, type ConfiguratorAction, type ConfiguratorBuild } from "../api/configurator";
import { CompatibilityPanel } from "../features/compatibility/compatibility-panel";
import { PartPicker, type PartChoice } from "../features/part-picker/part-picker";
import { CityPicker, type CityPickerProps } from "../features/welcome/welcome";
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

type ConfiguratorRouteProps = {
  cityPicker: CityPickerProps;
  consultation: Consultation;
  session: ConsultationSession;
};

export function ConfiguratorRoute({ cityPicker, consultation, session }: ConfiguratorRouteProps) {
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
    const recoverCity = confirmed.current !== current && action.type === "setCity";
    if (confirmed.current !== current && !recoverCity) return;
    const { context, signal } = session.begin(recoverCity ? "restore" : "change");
    actionRequest.current = context.requestId;
    setError("");
    setChanging(true);
    try {
      // A city removed from a new catalog prevents preview until the user selects another location.
      const result = recoverCity
        ? await requestBuild({ ...context, cityId: action.cityId }, signal)
        : await requestBuild(context, signal, action);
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

  const occupiedMemorySlots = currentBuild?.checks.find(
    ({ ruleId, state }) => (ruleId === "34.2" || ruleId === "34.2A") && state !== "not_applicable",
  )?.resources.find(({ id }) => id === "dimmSlots")?.required;

  function updateBudget(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const value = new FormData(event.currentTarget).get("budgetKzt");
    if (typeof value !== "string") return;
    const budgetKzt = value === "" ? null : Number(value);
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
          <fieldset disabled={loading || changing}>
            <CityPicker {...cityPicker} onCityChange={(cityId) => {
              if (cityId !== consultation.cityId) void change({ type: "setCity", cityId });
            }} />
          </fieldset>
          <fieldset disabled={locked}>
            <form className="component-row flex-wrap" onSubmit={updateBudget}>
              <label>
                Бюджет, ₸
                <input
                  className="component-action"
                  key={consultation.sessionId + ":" + consultation.needs.budgetKzt}
                  type="number"
                  name="budgetKzt"
                  min={0}
                  max={Number.MAX_SAFE_INTEGER}
                  step={1}
                  defaultValue={consultation.needs.budgetKzt ?? ""}
                />
              </label>
              <button className="component-action" type="submit">Применить бюджет</button>
            </form>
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
              const addLabel = selected.length === 0 ? "Выбрать" : "Добавить ещё";
              return (
                <li key={id}>
                  <div className="component-row">
                    <span className="component-name">{name}</span>
                    {canSelect && (selected.length === 0 || repeat) && (
                      <PartPicker
                        key={consultation.sessionId + ":" + consultation.revision}
                        action={{ type: "add" }}
                        category={id}
                        categoryName={name}
                        cityId={consultation.cityId}
                        catalogVersion={consultation.catalogVersion}
                        onChoose={choose}
                        trigger={
                          <button
                            className="component-action"
                            type="button"
                            aria-label={addLabel + ": " + name}
                            disabled={locked}
                          >
                            <Plus size={17} aria-hidden="true" />
                            {addLabel}
                          </button>
                        }
                      />
                    )}
                  </div>
                  {id === "memory" && occupiedMemorySlots != null && (
                    <p className="config-note">Занято слотов памяти: {priceFormat.format(occupiedMemorySlots)}</p>
                  )}
                  {selected.length > 0 && (
                    <ul className="component-list">
                      {selected.map(({ lineId, product, sku, quantity, owned }) => (
                        <li key={lineId} className="component-row flex-wrap">
                          <span className="component-name basis-full sm:basis-auto">{product?.title ?? sku} · {quantity} шт.</span>
                          <label>
                            <input type="checkbox" checked={owned} disabled={locked || (!owned && !product?.canMarkOwned)}
                              onChange={(event) => void change({ type: "setOwned", lineId, owned: event.currentTarget.checked })}
                            />
                            Уже есть
                          </label>
                          {canSelect && (
                            <PartPicker
                              key={consultation.sessionId + ":" + consultation.revision}
                              action={{ type: "replace", lineId }}
                              category={id}
                              categoryName={name}
                              cityId={consultation.cityId}
                              catalogVersion={consultation.catalogVersion}
                              onChoose={choose}
                              trigger={
                                <button className="component-action" type="button" disabled={locked}
                                  aria-label={"Заменить: " + (product?.title ?? sku)}
                                >Заменить</button>
                              }
                            />
                          )}
                          <button className="component-action" type="button" disabled={locked}
                            aria-label={"Удалить: " + (product?.title ?? sku)}
                            onClick={() => void change({ type: "remove", lineId })}
                          >Удалить</button>
                        </li>
                      ))}
                    </ul>
                  )}
                </li>
              );
            })}
            {lines.filter(({ product }) => product === null).map(({ lineId, sku }) => (
              <li className="component-row" key={lineId}>
                <span className="component-name">{sku}{currentBuild && " · Нет данных в каталоге"}</span>
                <button className="component-action" type="button" disabled={locked}
                  onClick={() => void change({ type: "remove", lineId })}
                >Удалить</button>
              </li>
            ))}
          </ul>
        </section>
        <section className="config-surface config-summary" aria-live="polite">
          <div>
            <h2>Ваша конфигурация</h2>
            {currentBuild && lines.length > 0 && (
              <p className="config-note">{currentBuild.completed ? "Состав заполнен" : "Состав не заполнен"}</p>
            )}
            {currentBuild && !currentBuild.incompletePrice && (currentBuild.overBudgetKzt ?? 0) > 0 && (
              <p className="config-note">Превышение бюджета: {priceFormat.format(currentBuild.overBudgetKzt ?? 0)} ₸</p>
            )}
            {currentBuild?.incompletePrice && <p className="config-note">Не все цены подтверждены</p>}
            {currentBuild && lines.length === 0 && <p className="config-note">Комплектующие ещё не выбраны</p>}
            {loading && <p className="config-note">Проверяем сборку…</p>}
          </div>
          <span className="config-total">
            {currentBuild?.knownTotalKzt != null ? priceFormat.format(currentBuild.knownTotalKzt) + " ₸" : "—"}
          </span>
        </section>
      </div>
      {currentBuild && (
        <CompatibilityPanel
          checks={currentBuild.checks}
          recommendations={currentBuild.recommendations}
          lines={lines.map(({ lineId, product, sku }) => ({ lineId, title: product?.title ?? sku }))}
        />
      )}
      <div className="consult-bar">
        <a href="/">
          <MessageCircle size={17} aria-hidden="true" />
          Перейти в чат
        </a>
      </div>
    </main>
  );
}
