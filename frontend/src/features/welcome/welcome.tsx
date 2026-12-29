import { useId, useLayoutEffect, useRef } from "react";
import { ChevronRight, Cpu, MessageCircle } from "lucide-react";
import type { CityList } from "./use-catalog-cities";
import "./welcome.css";

const examples = [
  "Собери ПК для CS2 за 500 000 ₸",
  "Проверь мою сборку",
];

export type CityPickerProps = {
  cityId: string | null;
  onCityChange: (cityId: string | null) => void;
  list: CityList;
  retryLoad: () => void;
  showRetry: boolean;
};

type WelcomeProps = {
  cityPicker: CityPickerProps;
  onSelectExample: (example: string) => void;
  temporary: boolean;
};

export function CityPicker({
  cityId,
  onCityChange,
  list,
  retryLoad,
  showRetry,
}: CityPickerProps) {
  const selectId = useId();
  const skip = useRef<HTMLButtonElement>(null);
  const retryFocused = useRef(false);

  useLayoutEffect(() => {
    if (list.status !== "ready" || !retryFocused.current) return;
    if (document.activeElement === document.body) skip.current?.focus();
    retryFocused.current = false;
  }, [list.status]);

  const cities = list.status === "ready" ? list.cities : [];
  const cityMissing = cityId !== null && !cities.some((city) => city.id === cityId);

  return (
    <div className="welcome-city">
      <label htmlFor={selectId}>Ваш город</label>
      <div className="welcome-city-actions">
        <select
          id={selectId}
          value={cityId ?? ""}
          disabled={list.status !== "ready"}
          onChange={(event) => onCityChange(event.target.value || null)}
        >
          <option value="">Казахстан</option>
          {cityMissing && <option value={cityId} disabled>Выбранный город</option>}
          {cities.map((city) => (
            <option key={city.id} value={city.id}>{city.name}</option>
          ))}
        </select>
        <button ref={skip} type="button" onClick={() => onCityChange(null)}>
          Пропустить
        </button>
      </div>
      <div role="status" className="welcome-city-status">
        {list.status === "loading" && "Загружаем список городов…"}
        {list.status === "failed" && "Список городов пока недоступен."}
        {list.status === "ready" && cityMissing && "Выбранного города нет в списке."}
      </div>
      {showRetry && (
        <button
          type="button"
          aria-disabled={list.status === "loading"}
          onClick={retryLoad}
          onFocus={() => { retryFocused.current = true; }}
          onBlur={() => { retryFocused.current = false; }}
        >
          Повторить
        </button>
      )}
    </div>
  );
}

export function Welcome({ cityPicker, onSelectExample, temporary }: WelcomeProps) {
  return (
    <>
      <div className="welcome-bubble">
        <h1>Какой ПК соберём?</h1>
        <p>Расскажите, во что хотите играть, какой у вас монитор и бюджет. Если детали уже есть, укажите их модели.</p>
      </div>
      <CityPicker {...cityPicker} />
      <ul className="chat-examples" aria-label="Примеры запросов">
        {examples.map((example) => (
          <li key={example}>
            <button type="button" onClick={() => onSelectExample(example)}>
              <MessageCircle size={16} aria-hidden="true" />
              {example}
            </button>
          </li>
        ))}
      </ul>
      <a className="manual-link" href="/configurator">
        <Cpu size={17} aria-hidden="true" />
        Подобрать комплектующие вручную
        <ChevronRight size={16} aria-hidden="true" />
      </a>
      {!temporary && <p className="welcome-note">Разговор остаётся на этом устройстве.</p>}
    </>
  );
}
