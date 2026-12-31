export type FeedbackType = "rating" | "specification" | "compatibility";

export type FeedbackBody = {
  type: FeedbackType;
  rating?: "helpful" | "not_helpful";
  comment?: string;
  sku?: string;
  ruleId?: string;
  answerId?: string;
};

type FeedbackResult =
  | { status: "accepted" }
  | { status: "invalid" | "conflict"; message: string }
  | { status: "retry"; message?: string };

export async function postFeedback(
  requestId: string,
  body: FeedbackBody,
): Promise<FeedbackResult> {
  try {
    const response = await fetch("/api/pilot/feedback", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ requestId, ...body }),
      credentials: "omit",
      referrerPolicy: "no-referrer",
      signal: AbortSignal.timeout(15000),
    });
    if (response.status === 413) {
      return { status: "invalid", message: "Обращение слишком большое. Сократите текст." };
    }
    const data: unknown = await response.json();

    if (typeof data !== "object" || data === null || !("requestId" in data) ||
      data.requestId !== requestId) {
      return { status: "retry" };
    }

    if (response.status === 201 && "id" in data &&
      typeof data.id === "string" && data.id.trim()) {
      return { status: "accepted" };
    }

    if ((response.status === 400 || response.status === 422) &&
      "message" in data && typeof data.message === "string" && data.message.trim()) {
      return { status: "invalid", message: data.message };
    }
    if (response.status === 409) {
      return { status: "conflict", message: "Повторите отправку, чтобы получить новый номер обращения." };
    }
    if (response.status === 503 && "code" in data && data.code === "feedback_unavailable") {
      return { status: "retry", message: "Приём обратной связи сейчас недоступен. Повторите отправку позже." };
    }
    if (response.status === 429 && "retryAfterSeconds" in data &&
      typeof data.retryAfterSeconds === "number" && Number.isInteger(data.retryAfterSeconds) &&
      data.retryAfterSeconds > 0) {
      return { status: "retry", message: `Слишком много обращений. Повторите отправку через ${data.retryAfterSeconds} сек.` };
    }
  } catch {
    // The server may have accepted the request before the connection failed.
  }

  return { status: "retry" };
}
