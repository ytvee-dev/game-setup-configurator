import { useRef } from "react";
import { ArrowUp } from "lucide-react";
import type { ChatMessage } from "../api/chat";
import { Welcome, type CityPickerProps } from "../features/welcome/welcome";
import type { Consultation } from "../session/types";

type ChatRouteProps = {
  cityPicker: CityPickerProps;
  history: Consultation["history"];
  draft: string;
  onDraftChange: (draft: string) => void;
  temporary: boolean;
};

function isChatMessage(value: unknown): value is ChatMessage {
  return typeof value === "object" && value !== null &&
    "role" in value && (value.role === "user" || value.role === "assistant") &&
    "content" in value && typeof value.content === "string";
}

function assistantText(content: string) {
  return content.split(/(?<![\\*])\*\*((?!\s)[^*\r\n]+(?<!\s))\*\*(?!\*)/u)
    .map((part, index) => index % 2 === 0 ? part : <strong key={index}>{part}</strong>);
}

export function ChatRoute({ cityPicker, history, draft, onDraftChange, temporary }: ChatRouteProps) {
  const composer = useRef<HTMLTextAreaElement>(null);
  const messages = Array.isArray(history) ? history.filter(isChatMessage) : [];

  function selectExample(example: string) {
    onDraftChange(example);
    composer.current?.focus();
  }

  return (
    <main className="chat-route" tabIndex={-1}>
      <div className="chat-scroll">
        <div className="chat-content">
          <Welcome cityPicker={cityPicker} onSelectExample={selectExample} temporary={temporary} />
          {messages.length > 0 && (
            <ol aria-label="История чата" className="mt-4 grid gap-2">
              {messages.map(({ role, content }, index) => (
                <li
                  key={index}
                  className={`welcome-bubble whitespace-pre-wrap wrap-anywhere ${role === "user" ? "justify-self-end" : ""}`}
                >
                  <span className="sr-only">{role === "assistant" ? "Ассистент: " : "Вы: "}</span>
                  {role === "assistant" ? assistantText(content) : content}
                </li>
              ))}
            </ol>
          )}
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
