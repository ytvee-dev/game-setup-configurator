import { isBuild, type ConfiguratorBuild } from "./configurator";
import type { BuildSelection, Context, Needs, ResponseContext } from "../session/types";

export type ChatMessage = {
  readonly proposalSkus?: readonly (readonly string[])[];
  readonly proposalRevision?: number;
  readonly role: "user" | "assistant";
  readonly content: string;
};

export type ChatInput = {
  readonly message: string;
  readonly summary: string | null;
  readonly history: readonly ChatMessage[];
};

type ChatFailure = {
  readonly code: string;
  readonly message: string;
  readonly retryable: boolean;
  readonly retryAfterSeconds?: number;
};

export type Proposal = {
  id: string;
  build: ConfiguratorBuild;
  differences: string[];
  caveats: string[];
};

export function isProposal(value: unknown): value is Proposal {
  return isRecord(value) && typeof value.id === "string" && isBuild(value.build) &&
    value.build.knownTotalKzt !== null && !value.build.incompletePrice &&
    value.build.lines.every((line) => line.product !== null) &&
    isStringList(value.differences) && isStringList(value.caveats);
}

export type ChatFinal = ResponseContext & {
  readonly type: "final";
  readonly answerId: string;
  readonly text: string;
  readonly questions: readonly string[];
  readonly variants: readonly unknown[];
  readonly changes: readonly unknown[];
  readonly build: BuildSelection;
};

type ChatEvent =
  | ChatFinal
  | (ResponseContext & { readonly type: "progress"; readonly text: string })
  | (ResponseContext & ChatFailure & { readonly type: "error" });

export class ChatRequestError extends Error {
  constructor(readonly failure: ChatFailure) {
    super(failure.message);
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function isStringList(value: unknown): value is string[] {
  return Array.isArray(value) && value.every((item) => typeof item === "string");
}

function isNullableText(value: unknown): value is string | null {
  return value === null || typeof value === "string";
}

function isNatural(value: unknown): value is number {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
}

function isNeeds(value: unknown): value is Needs {
  if (!isRecord(value)) return false;
  const { goal, budgetKzt, games, resolution, targetFps, wifi, usb, peripherals, notes } = value;
  return (
    isNullableText(goal) && (budgetKzt === null || isNatural(budgetKzt)) &&
    isStringList(games) && isNullableText(resolution) && (targetFps === null || isNatural(targetFps)) &&
    (wifi === null || (isRecord(wifi) && isNullableText(wifi.minimum) && typeof wifi.integratedOnly === "boolean")) &&
    Array.isArray(usb) && usb.every((item) =>
      isRecord(item) && typeof item.connector === "string" && isNatural(item.minimumMbps) &&
      typeof item.location === "string" && isNatural(item.count) && typeof item.free === "boolean"
    ) &&
    isStringList(peripherals) && isNullableText(notes)
  );
}

function isBuildSelection(value: unknown): value is BuildSelection {
  return (
    isRecord(value) && isNatural(value.revision) && typeof value.catalogVersion === "string" &&
    isNullableText(value.cityId) && isNeeds(value.needs) && Array.isArray(value.lines) &&
    value.lines.every((line) =>
      isRecord(line) && typeof line.lineId === "string" && line.lineId.length > 0 &&
      typeof line.sku === "string" && line.sku.length > 0 && isNatural(line.quantity) &&
      line.quantity > 0 && typeof line.owned === "boolean"
    )
  );
}

function isVariant(value: unknown, allowAlternatives: boolean): boolean {
  if (!isRecord(value)) return false;
  const { id, groups, build, differences, alternatives, evidence, caveats } = value;
  return (
    typeof id === "string" && id.length > 0 &&
    Array.isArray(groups) && groups.every((group) =>
      group === "economy" || group === "optimal" || group === "maximum"
    ) &&
    isBuildSelection(build) && isStringList(differences) && isStringList(caveats) &&
    Array.isArray(evidence) && evidence.every(isRecord) &&
    Array.isArray(alternatives) &&
    (allowAlternatives
      ? alternatives.every((alternative) => isVariant(alternative, false))
      : alternatives.length === 0)
  );
}

function isConfirmedChange(value: unknown): boolean {
  if (!isRecord(value)) return false;
  const { type, lineId, sku, quantity, owned, cityId, needs } = value;
  const hasLine = typeof lineId === "string" && lineId.length > 0;
  const hasSku = typeof sku === "string" && sku.length > 0;
  const hasQuantity = isNatural(quantity) && quantity > 0;

  switch (type) {
    case "add":
      return hasSku && hasQuantity && typeof owned === "boolean";
    case "replace":
      return hasLine && hasSku;
    case "remove":
      return hasLine;
    case "setQuantity":
      return hasLine && hasQuantity;
    case "setOwned":
      return hasLine && typeof owned === "boolean";
    case "setCity":
      return isNullableText(cityId);
    case "setNeeds":
      return isNeeds(needs);
    default:
      return false;
  }
}

function isChatFailure(value: unknown): value is ChatFailure {
  return isRecord(value) && typeof value.code === "string" && typeof value.message === "string" &&
    typeof value.retryable === "boolean" &&
    (value.retryAfterSeconds === undefined || isNatural(value.retryAfterSeconds));
}

function parseEvent(line: string): ChatEvent {
  const value: unknown = JSON.parse(line);
  if (!isRecord(value)) throw new Error("Invalid chat event");
  const { requestId, sessionId, revision, catalogVersion, type, text } = value;
  if (
    typeof requestId !== "string" || typeof sessionId !== "string" ||
    !isNatural(revision) || typeof catalogVersion !== "string" || !catalogVersion.trim()
  ) throw new Error("Invalid chat event context");

  const context = { requestId, sessionId, revision, catalogVersion };
  if (type === "progress" && typeof text === "string") return { ...context, type, text };
  if (type === "error" && isChatFailure(value)) {
    const { code, message, retryable, retryAfterSeconds } = value;
    return { ...context, type, code, message, retryable, retryAfterSeconds };
  }
  if (type === "final" && typeof text === "string") {
    const { answerId, questions, variants, changes, build } = value;
    if (
      typeof answerId === "string" && answerId.length > 0 &&
      isStringList(questions) &&
      Array.isArray(variants) && variants.every((variant) => isVariant(variant, true)) &&
      Array.isArray(changes) && changes.every(isConfirmedChange) &&
      isBuildSelection(build) && build.revision === revision && build.catalogVersion === catalogVersion
    ) return { ...context, type, text, answerId, questions, variants, changes, build };
  }
  throw new Error("Invalid chat event payload");
}

export async function* streamChat(input: ChatInput, context: Context, signal: AbortSignal) {
  const { message, summary, history } = input;
  const response = await fetch("/api/pilot/chat", {
    method: "POST",
    headers: { "Content-Type": "application/json", Accept: "application/x-ndjson" },
    body: JSON.stringify({
      context,
      message,
      summary,
      history: history.map(({ role, content, proposalSkus, proposalRevision }) =>
        ({ role, content, proposalSkus, proposalRevision })),
    }),
    signal,
  });

  if (!response.ok) {
    const error: unknown = await response.json().catch(() => undefined);
    if (isRecord(error) && error.requestId === context.requestId && isChatFailure(error)) {
      throw new ChatRequestError(error);
    }
    throw new ChatRequestError({
      code: "chat_http_error",
      message: "Чат временно недоступен",
      retryable: response.status === 429 || response.status >= 500,
    });
  }

  const mediaType = response.headers.get("content-type")?.split(";")[0]?.trim().toLowerCase();
  if (mediaType !== "application/x-ndjson" || !response.body) {
    await response.body?.cancel().catch(() => {});
    throw new Error("Expected an NDJSON chat response");
  }

  const reader = response.body.getReader();
  const decoder = new TextDecoder("utf-8", { fatal: true });
  let buffer = "";
  try {
    while (true) {
      signal.throwIfAborted();
      const chunk = await reader.read();
      buffer += decoder.decode(chunk.value, { stream: !chunk.done });

      let newline = buffer.indexOf("\n");
      while (newline !== -1) {
        const line = buffer.slice(0, newline);
        buffer = buffer.slice(newline + 1);
        signal.throwIfAborted();
        if (line.trim()) yield parseEvent(line);
        newline = buffer.indexOf("\n");
      }
      if (chunk.done) return;
    }
  } finally {
    // The route ends after the first terminal event, even if the server keeps sending.
    void reader.cancel().catch(() => {});
    reader.releaseLock();
  }
}
