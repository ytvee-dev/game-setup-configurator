import { useId } from "react";
import "./compatibility-modes.css";

type MountingResult = {
  readonly state: true | false | null | "pending" | "not_applicable";
  readonly reason?: string;
  readonly remedy?: string;
};

type MemoryMode = {
  readonly standardMtps: number | null;
  readonly targetMtps: number | null;
  readonly reason?: string;
  readonly overclockProfile?: "XMP" | "EXPO";
};

type StorageMode = {
  readonly lineId: string;
  readonly title: string;
  readonly targetMode: string | null;
  readonly actualMode: string | null;
  readonly slot?: string;
  readonly slotPotential?: string;
  readonly reason?: string;
};

type ColorNotice = {
  readonly group: "system" | "peripherals";
  readonly positions: readonly {
    readonly lineId: string;
    readonly title: string;
    readonly colors: readonly [string, ...string[]];
  }[];
};

type CompatibilityModesProps = {
  readonly mounting?: MountingResult;
  readonly memory?: MemoryMode;
  readonly storage?: readonly StorageMode[];
  readonly colorNotices?: readonly ColorNotice[];
};

const colorGroupLabels = {
  system: "Системный блок",
  peripherals: "Периферия",
};

const speedFormat = new Intl.NumberFormat("ru-KZ");
const unknown = "Недостаточно данных";

function speedLabel(speed: number | null) {
  return speed === null ? unknown : `${speedFormat.format(speed)} МТ/с`;
}

function mountingLabel(state: MountingResult["state"]) {
  switch (state) {
    case true:
      return "Установка подтверждена";
    case false:
      return "Конфликт монтажа";
    case null:
      return "Требуется консультация";
    case "pending":
      return "Ожидает выбора";
    case "not_applicable":
      return null;
  }
}

export function CompatibilityModes({
  mounting,
  memory,
  storage = [],
  colorNotices = [],
}: CompatibilityModesProps) {
  const headingId = useId();
  const mountingStatus = mounting ? mountingLabel(mounting.state) : null;

  if (!mountingStatus && !memory && storage.length === 0 && colorNotices.length === 0) return null;

  return (
    <section className="compatibility-modes" aria-labelledby={headingId}>
      <h2 id={headingId}>Установка, режимы и внешний вид</h2>

      {mounting && mountingStatus && (
        <div className="compatibility-modes__card">
          <h3>Разъёмы Back Connect</h3>
          <p><strong>{mountingStatus}</strong></p>
          {mounting.reason && <p>{mounting.reason}</p>}
          {mounting.remedy && mounting.remedy !== mounting.reason && <p>{mounting.remedy}</p>}
        </div>
      )}

      {memory && (
        <div className="compatibility-modes__card">
          <h3>Оперативная память</h3>
          <dl>
            <dt>Подтверждённая штатная скорость</dt>
            <dd>{speedLabel(memory.standardMtps)}</dd>
            <dt>Целевая скорость</dt>
            <dd>{speedLabel(memory.targetMtps)}</dd>
          </dl>
          {memory.reason && <p>{memory.reason}</p>}
          {memory.overclockProfile && (
            <p className="compatibility-modes__notice">
              <strong>Предупреждение о разгоне.</strong>{" "}
              Для целевой скорости требуется {memory.overclockProfile}. Стабильность разгона не гарантируется.
            </p>
          )}
        </div>
      )}

      {storage.map(({ lineId, title, targetMode, actualMode, slot, slotPotential, reason }) => (
        <div className="compatibility-modes__card" key={lineId}>
          <h3>SSD · {title}</h3>
          <dl>
            <dt>Целевой режим</dt>
            <dd>{targetMode ?? unknown}</dd>
            <dt>Фактический режим</dt>
            <dd>{actualMode ?? unknown}</dd>
            {slot && (
              <>
                <dt>Слот</dt>
                <dd>{slot}</dd>
              </>
            )}
            {slotPotential && (
              <>
                <dt>Потенциал доступного слота</dt>
                <dd>{slotPotential}</dd>
              </>
            )}
          </dl>
          {reason && <p>{reason}</p>}
        </div>
      ))}

      {colorNotices.map(({ group, positions }) => (
        <div className="compatibility-modes__card" key={group}>
          <h3>{colorGroupLabels[group]}</h3>
          <p>У перечисленных моделей нет общего цвета.</p>
          <ul>
            {positions.map(({ lineId, title, colors }) => (
              <li key={lineId}>{title} · {colors.join(", ")}</li>
            ))}
          </ul>
        </div>
      ))}
    </section>
  );
}
