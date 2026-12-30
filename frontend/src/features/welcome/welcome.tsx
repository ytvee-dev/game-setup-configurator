import { ChevronRight, Cpu, MessageCircle } from "lucide-react";
import "./welcome.css";

const examples = [
  "Собери ПК для CS2 за 1 200 000 ₸",
  "Проверь мою сборку",
];

type WelcomeProps = {
  onSelectExample: (example: string) => void;
  hasParts: boolean;
  temporary: boolean;
};

export function Welcome({ hasParts, onSelectExample, temporary }: WelcomeProps) {
  return (
    <>
      <div className="welcome-bubble">
        <h1>Какой ПК соберём?</h1>
        <p>Расскажите, во что хотите играть, какой у вас монитор и бюджет. Если детали уже есть, укажите их модели.</p>
      </div>
      <ul className="chat-examples" aria-label="Примеры запросов">
        {(hasParts ? examples : examples.slice(0, 1)).map((example) => (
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
      <p className="welcome-note">
        {!temporary && "История сохраняется в браузере. "}
        Для ответа сообщения и состав ПК передаются сервису ИИ.
      </p>
    </>
  );
}
