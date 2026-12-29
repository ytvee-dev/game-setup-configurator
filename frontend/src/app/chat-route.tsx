import { useRef } from "react";
import { ArrowUp } from "lucide-react";
import { Welcome, type CityPickerProps } from "../features/welcome/welcome";

type ChatRouteProps = {
  cityPicker: CityPickerProps;
  draft: string;
  onDraftChange: (draft: string) => void;
  temporary: boolean;
};

export function ChatRoute({ cityPicker, draft, onDraftChange, temporary }: ChatRouteProps) {
  const composer = useRef<HTMLTextAreaElement>(null);

  function selectExample(example: string) {
    onDraftChange(example);
    composer.current?.focus();
  }

  return (
    <main className="chat-route" tabIndex={-1}>
      <div className="chat-scroll">
        <div className="chat-content">
          <Welcome cityPicker={cityPicker} onSelectExample={selectExample} temporary={temporary} />
        </div>
      </div>
      <div className="composer-dock">
        <div className="composer">
          <label className="sr-only" htmlFor="draft">Сообщение</label>
          <textarea
            id="draft"
            ref={composer}
            rows={1}
            placeholder="Опишите ваш игровой ПК…"
            value={draft}
            onChange={(event) => onDraftChange(event.target.value)}
          />
          <button type="button" aria-label="Отправить" title="Отправка пока недоступна" disabled>
            <ArrowUp size={21} aria-hidden="true" />
          </button>
        </div>
        <p className="composer-hint">Отправка сообщений пока недоступна.</p>
      </div>
    </main>
  );
}
