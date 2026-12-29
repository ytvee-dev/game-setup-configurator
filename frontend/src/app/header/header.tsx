import { Box, Cpu, MessageCircle, SquarePen } from "lucide-react";
import { Feedback } from "../../features/feedback/feedback";

type HeaderProps = {
  currentPage: "chat" | "configurator";
  location: string;
  canReset: boolean;
  onReset: () => void;
};

export function Header({ currentPage, location, canReset, onReset }: HeaderProps) {
  return (
    <header className="app-header">
      <div className="header-inner">
        <div className="brand">
          <span className="brand-icon" aria-hidden="true">
            <Box size={21} />
          </span>
          <div className="brand-copy">
            <strong>Сборка</strong>
            <span>{location}</span>
          </div>
        </div>
        <nav className="header-nav" aria-label="Основная навигация">
          <a
            className="header-action"
            href="/"
            aria-current={currentPage === "chat" ? "page" : undefined}
            title="Чат"
          >
            <MessageCircle size={18} aria-hidden="true" />
            <span>Чат</span>
          </a>
          <a
            className="header-action"
            href="/configurator"
            aria-current={currentPage === "configurator" ? "page" : undefined}
            title="Конфигуратор"
          >
            <Cpu size={18} aria-hidden="true" />
            <span>Конфигуратор</span>
          </a>
          <Feedback />
          {currentPage === "chat" && (
            <button
              className="header-action"
              type="button"
              title="Начать заново"
              disabled={!canReset}
              onClick={onReset}
            >
              <SquarePen size={18} aria-hidden="true" />
              <span>Начать заново</span>
            </button>
          )}
        </nav>
      </div>
    </header>
  );
}
