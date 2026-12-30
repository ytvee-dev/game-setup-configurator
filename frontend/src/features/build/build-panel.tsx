import { ArrowLeftRight, Trash2 } from "lucide-react";
import { Accordion } from "../accordion";
import { useId, useState } from "react";
import type { Product } from "../../api/catalog";
import type { Line, Needs } from "../../session/types";
import "./build-panel.css";

const categories = [
  { id: "gpu", label: "Видеокарта", initial: true },
  { id: "memory", label: "Оперативная память", initial: true, repeat: true },
  { id: "cpu", label: "Процессор", initial: true },
  { id: "motherboard", label: "Материнская плата" },
  { id: "cooling", label: "Охлаждение процессора" },
  { id: "storage", label: "Накопители", repeat: true },
  { id: "case", label: "Корпус" },
  { id: "psu", label: "Блок питания" },
  { id: "sound", label: "Звуковая карта" },
  { id: "accessories", label: "Дополнительные детали", repeat: true },
  { id: "peripherals", label: "Периферия", repeat: true, optional: true },
] as const satisfies readonly Category[];

type Category = {
  id: string;
  label: string;
  initial?: boolean;
  repeat?: boolean;
  optional?: boolean;
};

type CategoryId = (typeof categories)[number]["id"];
type BuildLine = Line & {
  readonly product: Pick<Product, "category" | "title" | "images" | "priceKzt" | "availability" | "canMarkOwned" | "reason">;
};

type BuildCheck = {
  readonly ruleId: string;
  readonly state: boolean | null | "pending" | "not_applicable";
  readonly resources: readonly { readonly id: string; readonly required: number | null }[];
};

export type BuildPanelData = {
  readonly lines: readonly BuildLine[];
  readonly needs: Pick<Needs, "peripherals">;
  readonly checks: readonly BuildCheck[];
  readonly completed: boolean;
  readonly knownTotalKzt: number | null;
  readonly incompletePrice: boolean;
  readonly overBudgetKzt: number | null;
};

export type BuildSelectionIntent =
  | { type: "add"; category: CategoryId }
  | { type: "replace"; category: CategoryId; lineId: string };

export type BuildChangeIntent =
  | { type: "remove"; lineId: string }
  | { type: "setOwned"; lineId: string; owned: boolean };

type BuildActions = {
  onSelect: (intent: BuildSelectionIntent) => void;
  onChange: (intent: BuildChangeIntent) => void;
};

type BuildPanelProps = BuildActions & {
  build: BuildPanelData;
  pending?: boolean;
  actionError?: string;
};

const initialCategories: readonly Category[] = categories.filter((category) => "initial" in category);

const availability: Record<Product["availability"], string> = {
  local: "В наличии",
  delivery: "Доставка из другого города",
  national: "В наличии в Казахстане",
  unavailable: "Нет в продаже",
  unknown: "Наличие уточняется",
};

const numberFormat = new Intl.NumberFormat("ru-KZ");

function formatPrice(kzt: number) {
  return numberFormat.format(kzt) + " ₸";
}

function isWebImage(source: string) {
  try {
    const url = new URL(source);
    return (url.protocol === "https:" || url.protocol === "http:") && !url.username && !url.password;
  } catch {
    return false;
  }
}

function BuildPhoto({ source }: { source: string | undefined }) {
  const [failed, setFailed] = useState(false);

  if (!source || failed) return <span className="build-photo">Нет фото</span>;

  return (
    <img
      className="build-photo"
      src={source}
      alt=""
      width={56}
      height={56}
      loading="lazy"
      referrerPolicy="no-referrer"
      onError={() => setFailed(true)}
    />
  );
}

function BuildRow({ line, category, canSelect, pending, onSelect, onChange }: BuildActions & {
  line: BuildLine;
  category: CategoryId;
  canSelect: boolean;
  pending: boolean;
}) {
  const { lineId, sku, quantity, owned, product } = line;
  const photo = product.images.find(isWebImage);
  const label = product.title + ", " + sku + (owned ? ", уже есть" : ", к покупке");
  const status = availability[product.availability];

  return (
    <li className="build-row">
      <BuildPhoto key={photo} source={photo} />
      <div className="build-row-info">
        <strong>{product.title}</strong>
        <span>Артикул {sku} · {quantity} шт.</span>
        {owned ? (
          <span>Доставка не нужна</span>
        ) : (
          <>
            <span>{product.priceKzt === null ? "Цена уточняется" : formatPrice(product.priceKzt) + " за шт."}</span>
            <span>{status}</span>
            {product.reason && product.reason !== status && <span>{product.reason}</span>}
          </>
        )}
        <div className="build-controls">
          <label>
            <input
              type="checkbox"
              aria-label={"Уже есть: " + label}
              checked={owned}
              disabled={pending || (!owned && !product.canMarkOwned)}
              onChange={(event) => onChange({ type: "setOwned", lineId, owned: event.currentTarget.checked })}
            />
            Уже есть
          </label>
          <button
            type="button"
            aria-label={"Заменить: " + label}
            disabled={pending || !canSelect}
            onClick={() => onSelect({ type: "replace", category, lineId })}
          >
            <ArrowLeftRight size={16} aria-hidden="true" />Заменить
          </button>
          <button
            type="button"
            aria-label={"Удалить: " + label}
            disabled={pending}
            onClick={() => onChange({ type: "remove", lineId })}
          >
            <Trash2 size={16} aria-hidden="true" />Удалить
          </button>
        </div>
      </div>
    </li>
  );
}

export function BuildPanel({ build, pending = false, actionError, onSelect, onChange }: BuildPanelProps) {
  const headingId = useId();
  const summaryId = useId();
  const hasInitial = initialCategories.every(({ id }) => build.lines.some(({ product }) => product.category === id));
  const memorySlotsUsed = build.checks
    .find(({ ruleId, state }) => (ruleId === "34.2" || ruleId === "34.2A") && state !== "not_applicable")
    ?.resources.find(({ id }) => id === "dimmSlots")?.required;

  return (
    <div className="build-panel">
      <section className="build-card" aria-labelledby={headingId}>
        <h2 id={headingId}>Комплектующие</h2>
        {!hasInitial && <p>Чтобы открыть остальные категории, выберите видеокарту, оперативную память и процессор.</p>}
        <div role="alert">{actionError}</div>
        {categories.map((category: Category & { id: CategoryId }) => {
          const lines = build.lines.filter(({ product }) => product.category === category.id);
          const canSelect = hasInitial || Boolean(category.initial);

          if (!canSelect && lines.length === 0) return null;

          const addLabel = lines.length === 0 ? "Добавить" : "Добавить ещё";
          const addButton = (lines.length === 0 || category.repeat) && (
            <button
              className="build-add"
              type="button"
              aria-label={addLabel + ": " + category.label}
              disabled={pending || !canSelect}
              onClick={() => onSelect({ type: "add", category: category.id })}
            >
              {addLabel}
            </button>
          );

          if (category.optional && lines.length === 0 && build.needs.peripherals.length === 0) {
            return (
              <Accordion key={category.id} className="build-group" title={category.label}>
                {addButton}
              </Accordion>
            );
          }

          return (
            <section key={category.id} className="build-group">
              <h3>{category.label}</h3>
              {category.id === "memory" && memorySlotsUsed != null && (
                <p>Занято слотов памяти: {numberFormat.format(memorySlotsUsed)}</p>
              )}
              {lines.length > 0 && (
                <ul className="build-rows">
                  {lines.map((line) => (
                    <BuildRow
                      key={line.lineId}
                      line={line}
                      category={category.id}
                      canSelect={canSelect}
                      pending={pending}
                      onSelect={onSelect}
                      onChange={onChange}
                    />
                  ))}
                </ul>
              )}
              {addButton}
            </section>
          );
        })}
      </section>
      <section className="build-card" aria-labelledby={summaryId}>
        <h2 id={summaryId}>Ваша конфигурация</h2>
        <div className="build-totals" role="status">
          <p>{build.completed ? "Состав заполнен" : "Состав не заполнен"}</p>
          {build.checks.some(({ state }) => state === false) && <p>Есть конфликт</p>}
          <p className="build-total">
            {build.incompletePrice ? "К покупке · неполный итог" : "К покупке"}
            <strong>{build.knownTotalKzt === null ? "Сумма пока не рассчитана" : formatPrice(build.knownTotalKzt)}</strong>
          </p>
          {build.incompletePrice && <p>Цена части позиций не подтверждена.</p>}
          {!build.incompletePrice && build.overBudgetKzt !== null && build.overBudgetKzt > 0 && (
            <p>Превышение бюджета: {formatPrice(build.overBudgetKzt)}</p>
          )}
        </div>
      </section>
    </div>
  );
}
