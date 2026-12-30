import { ArrowUpRight, Info, TriangleAlert } from "lucide-react";
import { Accordion } from "../accordion";
import { useId } from "react";
import "./compatibility-panel.css";

type Resource = {
  readonly id: string;
  readonly required: number | null;
  readonly available: number | null;
};

type CompatibilityCheck = {
  readonly ruleId: string;
  readonly lineIds: readonly string[];
  readonly reason: string | null;
  readonly remedy: string | null;
  readonly resources: readonly Resource[];
  readonly conditions: readonly string[];
} & (
  | { readonly state: boolean | "pending" | "not_applicable" }
  | { readonly state: null; readonly notice?: "consultation" | "missing-parameter" }
);

type CompatibilityLine = {
  readonly lineId: string;
  readonly title: string;
  readonly anchorId?: string;
  readonly category?: string;
  readonly quantity?: number;
};

type Recommendation = {
  readonly ruleId: string;
  readonly text: string;
};

type CompatibilityPanelProps = {
  readonly checks: readonly CompatibilityCheck[];
  readonly lines: readonly CompatibilityLine[];
  readonly recommendations?: readonly Recommendation[];
};

const noticeLabels = {
  consultation: "Требуется консультация",
  "missing-parameter": "Не хватает параметра",
};

function statusLabel(check: CompatibilityCheck) {
  switch (check.state) {
    case false:
      return "Конфликт";
    case "pending":
      return "Ожидает выбора";
    case null:
      return check.notice ? noticeLabels[check.notice] : "Недостаточно данных";
  }
  return null;
}

function baseRuleId(ruleId: string) {
  return ruleId.replace(/^(\d+\.\d+)[AB]$/, "$1");
}

const resourceLabels: ReadonlyMap<string, string> = new Map([
  ["lengthMm", "Длина, мм"],
  ["dimmSlots", "Слоты ОЗУ"],
]);

const formatNumber = new Intl.NumberFormat("ru-KZ");

export function CompatibilityPanel({ checks, lines, recommendations = [] }: CompatibilityPanelProps) {
  const headingId = useId();
  const lineById = new Map(lines.map((line) => [line.lineId, line]));
  const activeRules = new Set<string>();
  const inactiveRules = new Set<string>();
  const shown = new Set<string>();

  const diagnostics = checks.flatMap((check) => {
    const ruleId = baseRuleId(check.ruleId);
    if (check.state === "not_applicable") {
      inactiveRules.add(ruleId);
      return [];
    }

    activeRules.add(ruleId);
    const label = statusLabel(check);
    if (!label) return [];

    const lineIds = [...new Set(check.lineIds)].sort();
    const key = JSON.stringify([ruleId, lineIds]);
    if (shown.has(key)) return [];
    shown.add(key);

    const affectedLines = lineIds
      .map((lineId) => lineById.get(lineId))
      .filter((line) => line !== undefined);

    const hasDetails = Boolean(
      (check.remedy && check.remedy !== check.reason) || check.conditions.length || check.resources.length,
    );
    return [{ key, check, label, affectedLines, hasDetails }];
  });

  const advice = new Set(
    recommendations
      .filter(({ ruleId }) => !inactiveRules.has(baseRuleId(ruleId)) || activeRules.has(baseRuleId(ruleId)))
      .map(({ text }) => text),
  );

  if (diagnostics.length === 0 && advice.size === 0) return null;

  return (
    <section className="compatibility-panel" aria-labelledby={headingId}>
      <h2 id={headingId}>Совместимость</h2>
      {diagnostics.length > 0 && (
        <ul className="compatibility-panel__checks">
          {diagnostics.map(({ key, check, label, affectedLines, hasDetails }) => (
            <li key={key} className="compatibility-check" data-conflict={check.state === false}>
              <strong className="compatibility-panel__status">
                {check.state === false ? <TriangleAlert size={18} aria-hidden="true" /> : <Info size={18} aria-hidden="true" />}
                {label}
              </strong>
              {check.reason && <p>{check.reason}</p>}
              {affectedLines.length > 0 && (
                <ul className="compatibility-panel__positions" aria-label="Связанные позиции">
                  {affectedLines.map(({ lineId, title, anchorId, category, quantity }) => {
                    const content = (
                      <>
                        <span className="compatibility-panel__category">
                          {category ?? "Комплектующее"}{quantity && quantity > 1 ? ` × ${quantity}` : ""}
                          {anchorId && <ArrowUpRight size={16} aria-hidden="true" />}
                        </span>
                        <span>{title}</span>
                      </>
                    );
                    return (
                      <li key={lineId}>
                        {anchorId ? <a href={`#${encodeURIComponent(anchorId)}`}>{content}</a> : <div>{content}</div>}
                      </li>
                    );
                  })}
                </ul>
              )}
              {hasDetails && (
                <Accordion title={check.remedy && check.remedy !== check.reason ? "Как исправить" : "Подробности проверки"}>
                  <div className="compatibility-panel__details">
                    {check.remedy && check.remedy !== check.reason && <p>{check.remedy}</p>}
                    {check.conditions.map((condition) => <p key={condition}>{condition}</p>)}
                    {check.resources.length > 0 && (
                      <dl>
                        {check.resources.map(({ id, required, available }) => (
                          <div key={id}>
                            <dt>{resourceLabels.get(id) ?? id}</dt>
                            <dd>
                              Нужно {required === null ? "—" : formatNumber.format(required)}
                              {" · "}
                              Доступно {available === null ? "—" : formatNumber.format(available)}
                            </dd>
                          </div>
                        ))}
                      </dl>
                    )}
                  </div>
                </Accordion>
              )}
            </li>
          ))}
        </ul>
      )}
      {advice.size > 0 && (
        <div className="compatibility-panel__advice">
          <h3>Советы</h3>
          <ul>{[...advice].map((text) => <li key={text}>{text}</li>)}</ul>
        </div>
      )}
    </section>
  );
}
