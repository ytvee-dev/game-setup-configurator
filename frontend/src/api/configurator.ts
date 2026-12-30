import type { Product } from "./catalog";
import type { BuildSelection, Context, Line, Needs, ResponseContext } from "../session/types";

export type ConfiguratorAction =
  | { type: "add"; sku: string; quantity: number; owned: boolean }
  | { type: "replace"; sku: string; lineId: string }
  | { type: "setQuantity"; lineId: string; quantity: number }
  | { type: "remove"; lineId: string }
  | { type: "setOwned"; lineId: string; owned: boolean }
  | { type: "setNeeds"; needs: Needs };

type DisplayProduct = Pick<Product, "category" | "title" | "priceKzt" | "canMarkOwned" | "specs" | "estimateOnly" | "reviewRequired"> & { availability?: Product["availability"] };

type BuildCheck = {
  ruleId: string;
  state: boolean | "pending" | "not_applicable" | null;
  lineIds: string[];
  reason: string | null;
  remedy: string | null;
  resources: { id: string; required: number | null; available: number | null }[];
  conditions: string[];
};

type BuildRecommendation = { ruleId: string; text: string };

export type ConfiguratorBuild = Omit<BuildSelection, "lines"> & {
  lines: readonly (Line & { product: DisplayProduct | null })[];
  knownTotalKzt: number | null;
  incompletePrice: boolean;
  checks: readonly BuildCheck[];
  recommendations: readonly BuildRecommendation[];
  completed: boolean;
  overBudgetKzt: number | null;
};

export class ConfiguratorError extends Error {
  constructor(readonly code: string, message: string) {
    super(message);
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function isText(value: unknown): value is string {
  return typeof value === "string" && value.trim().length > 0;
}

function isNullableText(value: unknown): value is string | null {
  return value === null || typeof value === "string";
}

function isNatural(value: unknown): value is number {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
}

function isNullableNatural(value: unknown): value is number | null {
  return value === null || isNatural(value);
}

function isStringList(value: unknown): value is string[] {
  return Array.isArray(value) && value.every((item) => typeof item === "string");
}

function isNeeds(value: unknown): value is Needs {
  if (!isRecord(value)) return false;
  const { goal, budgetKzt, games, resolution, targetFps, wifi, usb, peripherals, notes } = value;
  return (
    isNullableText(goal) && isNullableNatural(budgetKzt) && isStringList(games) &&
    isNullableText(resolution) && isNullableNatural(targetFps) &&
    (wifi === null ||
      (isRecord(wifi) && isNullableText(wifi.minimum) && typeof wifi.integratedOnly === "boolean")) &&
    Array.isArray(usb) && usb.every((item) =>
      isRecord(item) && typeof item.connector === "string" && isNatural(item.minimumMbps) &&
      typeof item.location === "string" && isNatural(item.count) && typeof item.free === "boolean"
    ) &&
    isStringList(peripherals) && isNullableText(notes)
  );
}

function isProduct(value: unknown, sku: string): value is DisplayProduct {
  return isRecord(value) && value.sku === sku && isText(value.category) && isText(value.title) &&
    isNullableNatural(value.priceKzt) && typeof value.canMarkOwned === "boolean" &&
    (value.specs === undefined || (isRecord(value.specs) && Object.values(value.specs).every(isText))) &&
    (value.estimateOnly === undefined || typeof value.estimateOnly === "boolean") &&
    (value.reviewRequired === undefined || typeof value.reviewRequired === "boolean") &&
    (value.availability === undefined || value.availability === "unknown" || value.availability === "local" ||
      value.availability === "unavailable" || value.availability === "delivery" || value.availability === "national");
}

function isNullableNumber(value: unknown): value is number | null {
  return value === null || (typeof value === "number" && Number.isFinite(value));
}

function isCheck(value: unknown): value is BuildCheck {
  if (!isRecord(value)) return false;
  const { ruleId, state, lineIds, reason, remedy, resources, conditions } = value;
  return isText(ruleId) &&
    (typeof state === "boolean" || state === null || state === "pending" || state === "not_applicable") &&
    isStringList(lineIds) && isNullableText(reason) && isNullableText(remedy) &&
    Array.isArray(resources) && resources.every((resource) =>
      isRecord(resource) && isText(resource.id) &&
      isNullableNumber(resource.required) && isNullableNumber(resource.available)
    ) && isStringList(conditions);
}

function isRecommendation(value: unknown): value is BuildRecommendation {
  return isRecord(value) && isText(value.ruleId) && isText(value.text);
}

export function isBuild(value: unknown): value is ConfiguratorBuild {
  if (!isRecord(value) || !Array.isArray(value.lines)) return false;
  return isNatural(value.revision) && isText(value.catalogVersion) && isNullableText(value.cityId) &&
    isNeeds(value.needs) && isNullableNatural(value.knownTotalKzt) &&
    typeof value.incompletePrice === "boolean" && typeof value.completed === "boolean" &&
    isNullableNatural(value.overBudgetKzt) && Array.isArray(value.checks) && value.checks.every(isCheck) &&
    Array.isArray(value.recommendations) && value.recommendations.every(isRecommendation) &&
    value.lines.every((line) => isRecord(line) && isText(line.lineId) &&
      isText(line.sku) && isNatural(line.quantity) && line.quantity > 0 &&
      typeof line.owned === "boolean" && (line.product === null || isProduct(line.product, line.sku))) &&
    new Set(value.lines.map((line) => line.lineId)).size === value.lines.length;
}

export async function requestBuild(
  context: Context,
  signal: AbortSignal,
  action?: ConfiguratorAction,
): Promise<ResponseContext & { build: ConfiguratorBuild }> {
  const response = await fetch(action ? "/api/pilot/configurator" : "/api/pilot/preview", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(action ? { context, action } : context),
    signal,
  });
  const result: unknown = await response.json().catch(() => undefined);

  if (!response.ok) {
    if (isRecord(result) && result.requestId === context.requestId && isText(result.message)) {
      const code = response.status === 409 && result.code === "catalog_changed" ? "catalog_changed" : "rejected";
      throw new ConfiguratorError(code, result.message);
    }
    throw new Error("Сервер не смог проверить сборку. Повторите попытку.");
  }

  const expectedCity = context.cityId;
  if (!isRecord(result) || result.requestId !== context.requestId || result.sessionId !== context.sessionId ||
    result.revision !== context.revision || !isText(result.catalogVersion) ||
    !isBuild(result.build) || result.build.revision !== result.revision ||
    result.build.catalogVersion !== result.catalogVersion || result.build.cityId !== expectedCity) {
    throw new Error("Сервер вернул неполные данные сборки.");
  }

  const { requestId, sessionId, revision, catalogVersion, build } = result;
  return { requestId, sessionId, revision, catalogVersion, build };
}
