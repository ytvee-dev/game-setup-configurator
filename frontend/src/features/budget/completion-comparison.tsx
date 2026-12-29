import { useId } from "react";
import "./completion-comparison.css";

type Completion = {
  readonly purchaseKzt: number | null;
  readonly remainingKzt: number | null;
  readonly shortfallKzt: number | null;
  readonly exhaustive: boolean;
};

export type CompletionCandidate = {
  readonly sku: string;
  readonly title: string;
  readonly priceKzt: number | null;
  readonly completion?: Completion | null;
};

type CompletionComparisonProps = {
  readonly candidates: readonly CompletionCandidate[];
};

const moneyFormat = new Intl.NumberFormat("ru-KZ");

function priceLabel(amount: number | null) {
  return amount === null ? "Цена уточняется" : `${moneyFormat.format(amount)} ₸`;
}

function budgetLabel(shortfall: number) {
  return shortfall === 0 ? "В пределах бюджета" : `Выше бюджета на ${priceLabel(shortfall)}`;
}

export function CompletionComparison({ candidates }: CompletionComparisonProps) {
  const headingId = useId();

  if (candidates.length === 0) return null;

  return (
    <section className="completion-comparison" aria-labelledby={headingId}>
      <h2 id={headingId}>Стоимость завершения сборки</h2>
      <p>Свои детали учитываются при проверке совместимости. В сумму входят только покупки, включая запрошенную периферию.</p>
      <ul className="completion-comparison__list">
        {candidates.map(({ sku, title, priceKzt, completion }) => (
          <li className="completion-comparison__candidate" key={sku}>
            <h3>{title}</h3>
            <dl>
              <dt>Цена детали</dt>
              <dd>{priceLabel(priceKzt)}</dd>
              <dt>Стоимость завершения</dt>
              <dd>{completion ? priceLabel(completion.purchaseKzt) : "Расчёт недоступен"}</dd>
              {completion && (
                <>
                  <dt>Резерв на недостающие детали</dt>
                  <dd>{priceLabel(completion.remainingKzt)}</dd>
                </>
              )}
            </dl>
            {completion?.purchaseKzt != null && completion.shortfallKzt !== null && (
              <p>{budgetLabel(completion.shortfallKzt)}</p>
            )}
            {completion?.exhaustive === false && (
              <p>Поиск ограничен. Суммы относятся к найденному варианту.</p>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}
