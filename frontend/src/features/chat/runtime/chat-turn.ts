import { isProposal, ChatRequestError, streamChat, type ChatFinal, type ChatInput } from "../../../api/chat";
import type { ConsultationSession } from "../../../session/session";

type ChatTurnResult =
  | { readonly type: "final"; readonly event: ChatFinal }
  | { readonly type: "discarded" }
  | { readonly type: "error"; readonly error: ChatRequestError["failure"] };

type ChatTurnOptions = {
  readonly signal: AbortSignal;
  readonly fresh?: boolean;
  readonly onProgress?: (text: string) => void;
};

const interrupted = {
  code: "chat_interrupted",
  message: "Ответ прервался. Попробуйте ещё раз",
  retryable: true,
};

export async function runChatTurn(
  session: ConsultationSession,
  input: ChatInput,
  { signal, onProgress, fresh }: ChatTurnOptions,
): Promise<ChatTurnResult> {
  if (signal.aborted) return { type: "discarded" };
  await session.refresh();
  if (signal.aborted) return { type: "discarded" };

  const history = fresh ? null : session.getSnapshot().consultation.history;
  const { context, signal: requestSignal } = session.begin("change");
  const cancel = () => session.cancel(context.requestId);
  signal.addEventListener("abort", cancel, { once: true });
  let responseVersion = context.catalogVersion;

  try {
    let failure = interrupted;
    try {
      for await (const event of streamChat(input, context, requestSignal)) {
        if (
          event.requestId !== context.requestId ||
          (responseVersion !== undefined && event.catalogVersion !== responseVersion)
        ) continue;
        if (!(await session.isCurrent(event)) || requestSignal.aborted) continue;
        responseVersion = event.catalogVersion;

        if (event.type === "progress") {
          onProgress?.(event.text);
          continue;
        }
        if (event.type === "error") return { type: "error", error: event };

        const proposals = event.variants.filter(isProposal).map(({ id, build, differences, caveats }) => ({
          id, differences, caveats,
          build: {
            ...build,
            lines: build.lines.map(({ lineId, sku, owned, quantity, product }) => ({
              lineId, sku, owned, quantity,
              product: product && {
                sku, title: product.title, category: product.category,
                priceKzt: product.priceKzt, canMarkOwned: product.canMarkOwned,
              },
            })),
          },
        }));
        const saved = await session.accept(event, event.build, [
          ...(Array.isArray(history) ? history : []),
          { role: "user", content: input.message },
          { role: "assistant", content: event.text, answerId: event.answerId, proposals },
        ]);
        return saved ? { type: "final", event } : { type: "discarded" };
      }
    } catch (error) {
      if (error instanceof ChatRequestError) failure = error.failure;
    }

    await session.refresh();
    return requestSignal.aborted ? { type: "discarded" } : { type: "error", error: failure };
  } finally {
    signal.removeEventListener("abort", cancel);
    cancel();
  }
}
