import { ChevronDown } from "lucide-react";
import { useId, useState, type ReactNode } from "react";
import "./accordion.css";

type AccordionProps = {
  title: ReactNode;
  children: ReactNode;
  className?: string;
};

export function Accordion({ title, children, className }: AccordionProps) {
  const panelId = useId();
  const [expanded, setExpanded] = useState(false);

  return (
    <div className={className}>
      <button
        className="accordion-trigger"
        type="button"
        aria-expanded={expanded}
        aria-controls={panelId}
        onClick={() => setExpanded((value) => !value)}
      >
        <span>{title}</span>
        <ChevronDown size={18} aria-hidden="true" />
      </button>
      <div id={panelId} className="accordion-panel" inert={!expanded}>
        <div>{children}</div>
      </div>
    </div>
  );
}
