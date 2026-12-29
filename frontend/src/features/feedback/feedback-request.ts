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
  | { status: "invalid"; message: string }
  | { status: "retry" };

export async function postFeedback(
  requestId: string,
  body: FeedbackBody,
): Promise<FeedbackResult> {
  try {
    const response = await fetch("/api/pilot/feedback", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ requestId, ...body }),
    });
    const data: unknown = await response.json();

    if (typeof data !== "object" || data === null || !("requestId" in data) ||
      data.requestId !== requestId) {
      return { status: "retry" };
    }

    if (response.status === 201 && "id" in data &&
      typeof data.id === "string" && data.id.trim()) {
      return { status: "accepted" };
    }

    if ((response.status === 400 || response.status === 422 || response.status === 409) &&
      "message" in data && typeof data.message === "string" && data.message.trim()) {
      return { status: "invalid", message: data.message };
    }
  } catch {
    // The server may have accepted the request before the connection failed.
  }

  return { status: "retry" };
}
