import { Accordion } from "../accordion";
import { MessageSquareText } from "lucide-react";
import { useId, useRef, useState, type FormEvent, type KeyboardEvent } from "react";
import { createUuid } from "../../session/uuid";
import { postFeedback, type FeedbackBody, type FeedbackType } from "./feedback-request";
import "./feedback.css";

export function Feedback() {
  const titleId = useId();
  const formId = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const closeButton = useRef<HTMLButtonElement>(null);
  const typeSelect = useRef<HTMLSelectElement>(null);
  const submitButton = useRef<HTMLButtonElement>(null);
  const attempts = useRef(new Map<string, string>());
  const pending = useRef(false);
  const [type, setType] = useState<FeedbackType>("rating");
  const [sending, setSending] = useState(false);
  const [accepted, setAccepted] = useState(false);
  const [error, setError] = useState<{ message: string; retry?: boolean }>();

  function open() {
    dialog.current?.showModal();
  }

  function close() {
    dialog.current?.close();
    setAccepted(false);
    trigger.current?.focus();
  }

  function cycleFocus(event: KeyboardEvent<HTMLDialogElement>) {
    if (event.key !== "Tab") return;
    const first = accepted ? closeButton.current : sending ? submitButton.current : typeSelect.current;
    const boundary = event.shiftKey ? first : closeButton.current;
    if (event.target !== boundary) return;

    event.preventDefault();
    (event.shiftKey ? closeButton.current : first)?.focus();
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending.current || accepted) return;

    const form = event.currentTarget;
    const fields = new FormData(form);
    const rating = fields.get("rating");
    const comment = String(fields.get("comment") ?? "").trim();
    if (type === "rating" && rating !== "helpful" && rating !== "not_helpful") {
      setError({ message: "Выберите оценку." });
      form.querySelector<HTMLInputElement>('[name="rating"]')?.focus();
      return;
    }
    if (type !== "rating" && !comment) {
      setError({ message: "Опишите ошибку." });
      form.querySelector("textarea")?.focus();
      return;
    }

    if (Array.from(comment).length > 1000) {
      setError({ message: "Сократите комментарий до 1000 символов." });
      form.querySelector("textarea")?.focus();
      return;
    }

    const body: FeedbackBody = { type };
    if (type === "rating" && (rating === "helpful" || rating === "not_helpful")) body.rating = rating;
    if (comment) body.comment = comment;
    for (const name of ["sku", "ruleId", "answerId"] as const) {
      const value = String(fields.get(name) ?? "").trim();
      if (Array.from(value).length > 128) {
        setError({ message: "Сократите идентификатор до 128 символов." });
        form.querySelector<HTMLInputElement>(`[name="${name}"]`)?.focus();
        return;
      }
      if (value) body[name] = value;
    }

    const payload = JSON.stringify(body);
    let requestId = attempts.current.get(payload);
    if (!requestId) {
      requestId = createUuid();
      attempts.current.set(payload, requestId);
    }
    pending.current = true;
    setSending(true);
    setError(undefined);

    const result = await postFeedback(requestId, body);
    pending.current = false;
    setSending(false);

    if (result.status === "accepted") {
      attempts.current.clear();
      form.reset();
      setType("rating");
      setAccepted(true);
      if (dialog.current?.open) closeButton.current?.focus();
    } else if (result.status === "invalid") {
      setError({ message: result.message });
    } else if (result.status === "conflict") {
      attempts.current.delete(payload);
      setError({ message: result.message, retry: true });
    } else {
      setError({ message: result.message ?? "Не удалось подтвердить отправку. Повторите попытку.", retry: true });
    }
  }

  return (
    <>
      <button
        ref={trigger}
        type="button"
        className="header-action"
        aria-label="Обратная связь"
        aria-haspopup="dialog"
        title="Обратная связь"
        onClick={open}
      >
        <MessageSquareText size={18} aria-hidden="true" />
        <span>Обратная связь</span>
      </button>
      <dialog ref={dialog} className="feedback-dialog" aria-labelledby={titleId} onKeyDown={cycleFocus} onCancel={(event) => {
        event.preventDefault();
        close();
      }}>
        <h2 id={titleId}>Обратная связь</h2>
        <form id={formId} hidden={accepted} noValidate onSubmit={submit} onChange={() => setError(undefined)}>
          <fieldset className="feedback-fields" disabled={sending}>
            <label>
              Тип обращения
              <select ref={typeSelect} value={type} onChange={(event) => {
                const value = event.currentTarget.value;
                if (value === "rating" || value === "specification" || value === "compatibility") {
                  setType(value);
                }
              }}>
                <option value="rating">Оценить ответ</option>
                <option value="specification">Ошибка в характеристике</option>
                <option value="compatibility">Ошибка совместимости</option>
              </select>
            </label>
            {type === "rating" && (
              <fieldset className="feedback-rating">
                <legend>Оценка (обязательно)</legend>
                <label><input type="radio" name="rating" value="helpful" required /> Полезно</label>
                <label><input type="radio" name="rating" value="not_helpful" required /> Не помогло</label>
              </fieldset>
            )}
            <label>
              {type === "rating" ? "Комментарий (необязательно)" : "Описание ошибки (обязательно)"}
              <textarea name="comment" rows={3} required={type !== "rating"} aria-describedby={`${formId}-privacy`} />
            </label>
            <small id={`${formId}-privacy`}>Не указывайте контакты, личные данные или переписку.</small>
            <Accordion className="feedback-context" title="Добавить идентификаторы (необязательно)">
              <label>SKU товара<input name="sku" /></label>
              <label>ID правила<input name="ruleId" /></label>
              <label>ID ответа<input name="answerId" /></label>
            </Accordion>
          </fieldset>
          <div role="alert">{error?.message}</div>
        </form>
        <div role="status">
          {sending && "Отправляем обращение…"}
          {accepted && "Спасибо. Обращение принято."}
        </div>
        <div className="feedback-actions">
          {!accepted && (
            <button ref={submitButton} form={formId} type="submit" className="feedback-submit" aria-disabled={sending}>
              {error?.retry ? "Повторить отправку" : "Отправить"}
            </button>
          )}
          <button ref={closeButton} type="button" className="feedback-close" onClick={close}>
            Закрыть
          </button>
        </div>
      </dialog>
    </>
  );
}
