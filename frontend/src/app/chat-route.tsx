import { ArrowUp, Square } from "lucide-react";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { isProposal, type ChatMessage, type Proposal } from "../api/chat";
import { requestBuild } from "../api/configurator";
import { runChatTurn } from "../features/chat/runtime/chat-turn";
import { productName } from "../features/catalog/product-card";
import { Welcome } from "../features/welcome/welcome";
import type { ConsultationSession } from "../session/session";
import type { Consultation } from "../session/types";
import "./chat.css";

type ChatRouteProps = {
  session: ConsultationSession;
  consultation: Consultation;
  draft: string;
  onDraftChange: (draft: string) => void;
  onRestoreDraft: (draft: string) => void;
  temporary: boolean;
};

function assistantText(content: string) {
  return content.split(/\*\*([^*\n]+)\*\*/g)
    .map((part, index) => index % 2 === 0 ? part : <strong key={index}>{part}</strong>);
}

type Entry = ChatMessage & { proposals: Proposal[] };

function isCurrentProposal(
  { build }: Proposal,
  context: Pick<Consultation, "revision" | "cityId"> & { catalogVersion?: string | null },
) {
  return context.revision === build.revision + 1 &&
    context.catalogVersion === build.catalogVersion && context.cityId === build.cityId;
}

function messages(history: Consultation["history"]): Entry[] {
  if (!Array.isArray(history)) return [];
  return history.flatMap((item: unknown) => {
    if (!item || typeof item !== "object" || !("role" in item) ||
      (item.role !== "assistant" && item.role !== "user") ||
      !("content" in item) || typeof item.content !== "string") return [];
    const proposals = "proposals" in item && Array.isArray(item.proposals)
      ? item.proposals.filter(isProposal) : [];
    return [{ role: item.role, content: item.content, proposals }];
  });
}

const fmt = new Intl.NumberFormat("ru-KZ");
const price = (amount: number) => fmt.format(amount) + " ₸";

function Offer({ proposal, firstTotal, disabled, apply }: {
  proposal: Proposal;
  firstTotal?: number;
  disabled: boolean;
  apply: () => void;
}) {
  const { build, differences, caveats } = proposal;
  const total = build.knownTotalKzt ?? 0;
  return (
    <article className="chat-offer">
      <h3>{firstTotal !== undefined ? "Улучшенный вариант" : build.overBudgetKzt ? "Сверх бюджета" :
        build.completed ? "Основная сборка" : "Изменения в сборке"}</h3>
      <p className="chat-price">{price(total)}</p>
      {firstTotal !== undefined && <p>Доплата к основной сборке — {price(total - firstTotal)}</p>}
      {build.needs.budgetKzt != null && (
        <p>{build.overBudgetKzt ? "Сверх бюджета — " + price(build.overBudgetKzt) :
          "Остаток бюджета — " + price(build.needs.budgetKzt - total)}</p>
      )}
      {differences.map((text, i) => <p key={i}>{text}</p>)}
      <ul>
        {build.lines.map(({ lineId, product, owned, quantity, sku }) => (
          <li key={lineId}>
            <span>{productName(product?.title ?? sku)}{quantity > 1 && " × " + quantity}</span>
            <strong>{owned ? "Уже есть" : product?.priceKzt != null ? price(product.priceKzt * quantity) : "Без цены"}</strong>
          </li>
        ))}
      </ul>
      {caveats.map((text, i) => <p className="chat-warning" key={i}>{text}</p>)}
      <button type="button" className="chat-apply" disabled={disabled} onClick={apply}>Применить сборку</button>
    </article>
  );
}

export function ChatRoute({ session, consultation, draft, onDraftChange, onRestoreDraft, temporary }: ChatRouteProps) {
  const composer = useRef<HTMLTextAreaElement>(null);
  const scroll = useRef<HTMLDivElement>(null);
  const pending = useRef<AbortController | null>(null);
  const applying = useRef<string | null>(null);
  const [sending, setSending] = useState("");
  const [progress, setProgress] = useState("");
  const [checking, setChecking] = useState(false);
  const [error, setError] = useState("");
  const [applied, setApplied] = useState(false);
  const entries = messages(consultation.history);
  const busy = checking || !!sending;
  const lastOfferIndex = entries.reduce((last, entry, index) => entry.proposals.length ? index : last, -1);
  const lastOffer = entries[lastOfferIndex];
  const previousRequest = entries[lastOfferIndex - 1];
  const expiredOffer = lastOffer && lastOffer.proposals.every((proposal) => !isCurrentProposal(proposal, consultation));

  useEffect(() => () => {
    pending.current?.abort();
    if (applying.current) session.cancel(applying.current);
  }, [session]);

  useEffect(() => {
    const area = scroll.current;
    if (!area) return;
    const latest = area.querySelector<HTMLElement>(".chat-entry:last-of-type");
    if (!latest && !sending && !error) {
      area.scrollTop = 0;
    } else if (latest && !sending && !applied && !error) {
      area.scrollTop += latest.getBoundingClientRect().top - area.getBoundingClientRect().top - 12;
    } else {
      area.scrollTop = area.scrollHeight;
    }
  }, [entries.length, sending, applied, error]);

  async function send(event: FormEvent) {
    event.preventDefault();
    const message = draft.trim();
    if (!message || pending.current || applying.current) return;
    setError("");
    setApplied(false);
    setSending(message);
    setProgress("Подбираю ответ…");
    const controller = new AbortController();
    pending.current = controller;
    try {
      const history = entries.slice(-12).map(({ role, content }) => ({
        role, content: content.slice(0, 900),
      }));
      const result = await runChatTurn(session, { message, history, summary: null },
        { signal: controller.signal, onProgress: setProgress });
      if (controller.signal.aborted) return;
      if (result.type === "final") {
        onDraftChange("");
      }
      else if (result.type === "error") setError(result.error.message);
      else setError("Сборка изменилась. Отправьте запрос ещё раз.");
    } catch {
      setError("Не удалось получить ответ. Отправьте запрос ещё раз.");
    } finally {
      pending.current = null;
      setSending("");
    }
  }

  async function apply(proposal: Proposal) {
    if (pending.current || applying.current) return;
    const { build } = proposal;
    const { context, signal } = session.begin("change");
    applying.current = context.requestId;
    setChecking(true);
    setError("");
    const stale = "Состав или цены изменились. Запросите новый вариант в чате.";
    try {
      if (!isCurrentProposal(proposal, context)) throw new Error(stale);
      const lines = build.lines.map(({ lineId, sku, quantity, owned }) => ({ lineId, sku, quantity, owned }));
      const result = await requestBuild({ ...context, needs: build.needs, lines }, signal);
      const checked = result.build;
      if (checked.incompletePrice || checked.knownTotalKzt !== build.knownTotalKzt ||
        checked.needs.budgetKzt !== build.needs.budgetKzt ||
        checked.checks.some((check) => check.state === false) ||
        checked.lines.length !== lines.length || checked.lines.some((line, i) =>
          line.sku !== lines[i]?.sku || line.product?.priceKzt !== build.lines[i]?.product?.priceKzt) ||
        !(await session.accept(result, checked))) throw new Error(stale);
      setApplied(true);
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : stale);
    } finally {
      session.cancel(context.requestId);
      applying.current = null;
      setChecking(false);
    }
  }

  return (
    <main className="chat-route" tabIndex={-1}>
      <div className="chat-scroll" ref={scroll}>
        <div className="chat-content">
          <Welcome hasParts={consultation.lines.length > 0} onSelectExample={(example) => {
            if (!busy) { onDraftChange(example); composer.current?.focus(); }
          }} temporary={temporary} />
          {entries.map(({ role, content, proposals }, i) => (
            <section key={i} className="chat-entry" aria-label={role === "user" ? "Вы" : "Консультант"}>
              <p className={"chat-message " + role}>{role === "assistant" ? assistantText(content) : content}</p>
              {proposals.length > 0 && (
                <div className="chat-options">
                  {proposals.map((proposal, j) => (
                    <Offer key={proposal.id} proposal={proposal}
                      firstTotal={j ? proposals[0]?.build.knownTotalKzt ?? undefined : undefined}
                      disabled={busy || !isCurrentProposal(proposal, consultation)}
                      apply={() => void apply(proposal)} />
                  ))}
                </div>
              )}
            </section>
          ))}
          {sending && <p className="chat-message user">{sending}</p>}
          <div role="status">
            {busy && <p className="chat-message">{checking ? "Проверяю состав…" : progress}</p>}
            {error && <p className="chat-message">{error} <a href="/configurator">Открыть конфигуратор</a></p>}
            {applied && <p className="chat-message">Сборка применена. <a href="/configurator">Открыть конфигуратор</a></p>}
          </div>
          {expiredOffer && !applied && (
            <div className="chat-message">
              <p>Предложение устарело. Отправьте запрос заново для свежего подбора.</p>
              {previousRequest?.role === "user" && previousRequest.content.trim() && (
                <>
                  {draft !== "" && <p id="chat-retry-draft">Чтобы вернуть прошлый запрос, сначала очистите поле сообщения.</p>}
                  <button type="button" className="chat-apply chat-retry" disabled={busy || draft !== ""}
                    aria-describedby={draft !== "" ? "chat-retry-draft" : undefined}
                    onClick={() => {
                      if (pending.current || applying.current || draft !== "" || composer.current?.value !== "") return;
                      onRestoreDraft(previousRequest.content);
                      composer.current?.focus();
                    }}>Вернуть запрос в поле</button>
                </>
              )}
            </div>
          )}
        </div>
      </div>
      <div className="composer-frame">
        <div className="composer-dock">
          <form className="composer" onSubmit={(event) => void send(event)}>
            <label className="sr-only" htmlFor="draft">Сообщение</label>
            <textarea id="draft" ref={composer} rows={1} placeholder="Опишите ваш игровой ПК…"
              maxLength={2000} value={sending ? "" : draft} readOnly={busy}
              onChange={(event) => onDraftChange(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) {
                  event.preventDefault();
                  event.currentTarget.form?.requestSubmit();
                }
              }}
            />
            {sending ? (
              <button type="button" aria-label="Остановить ответ" onClick={() => pending.current?.abort()}>
                <Square size={16} aria-hidden="true" />
              </button>
            ) : (
              <button type="submit" aria-label="Отправить" disabled={!draft.trim() || checking}>
                <ArrowUp size={21} aria-hidden="true" />
              </button>
            )}
          </form>
          <p className="composer-hint">Проверяйте цены и совместимость перед покупкой</p>
        </div>
      </div>
    </main>
  );
}
