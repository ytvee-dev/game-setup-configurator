import { Accordion } from "../accordion";
import { MessageSquareText } from "lucide-react";
import { useId, useRef, useState, type KeyboardEvent } from "react";
import type { FeedbackType } from "./feedback-request";
import "./feedback.css";

export function Feedback() {
  const titleId = useId();
  const noticeId = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const closeButton = useRef<HTMLButtonElement>(null);
  const typeSelect = useRef<HTMLSelectElement>(null);
  const [type, setType] = useState<FeedbackType>("rating");

  function open() {
    dialog.current?.showModal();
  }

  function close() {
    dialog.current?.close();
    trigger.current?.focus();
  }

  function cycleFocus(event: KeyboardEvent<HTMLDialogElement>) {
    if (event.key !== "Tab") return;
    const first = typeSelect.current;
    const boundary = event.shiftKey ? first : closeButton.current;
    if (event.target !== boundary) return;

    event.preventDefault();
    (event.shiftKey ? closeButton.current : first)?.focus();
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
      <dialog ref={dialog} className="feedback-dialog" aria-labelledby={titleId} aria-describedby={noticeId} onKeyDown={cycleFocus} onCancel={(event) => {
        event.preventDefault();
        close();
      }}>
        <h2 id={titleId}>Обратная связь</h2>
        <p id={noticeId} className="feedback-notice">Отправка пока недоступна</p>
        <form noValidate onSubmit={(event) => event.preventDefault()}>
          <fieldset className="feedback-fields">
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
              <textarea name="comment" rows={3} required={type !== "rating"} aria-describedby={`${noticeId}-privacy`} />
            </label>
            <small id={`${noticeId}-privacy`}>Не указывайте контакты, личные данные или переписку.</small>
            <Accordion className="feedback-context" title="Добавить идентификаторы (необязательно)">
              <label>SKU товара<input name="sku" /></label>
              <label>ID правила<input name="ruleId" /></label>
              <label>ID ответа<input name="answerId" /></label>
            </Accordion>
          </fieldset>
        </form>
        <div className="feedback-actions">
          <button ref={closeButton} type="button" className="feedback-close" onClick={close}>
            Закрыть
          </button>
        </div>
      </dialog>
    </>
  );
}
