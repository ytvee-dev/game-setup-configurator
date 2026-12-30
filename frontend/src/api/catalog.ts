export type CatalogAvailability = "local" | "delivery" | "national" | "unavailable" | "unknown";
export type CatalogSort = "priceAsc" | "priceDesc";
export type CatalogFilters = Record<string, string[]>;

export type Product = {
  sku: string;
  category: string;
  title: string;
  manufacturerCode: string | null;
  url: string;
  images: string[];
  priceKzt: number | null;
  availability: CatalogAvailability;
  cities: string[];
  observedAt: string;
  selectable: boolean;
  canMarkOwned: boolean;
  reason: string | null;
  estimateOnly?: boolean;
  reviewRequired?: boolean;
  specs?: Record<string, string>;
};

export type CatalogPage = {
  catalogVersion: string;
  observedAt: string;
  items: Product[];
  filters: { id: string; values: string[] }[];
  nextCursor: string | null;
};

export type CatalogQuery = {
  category: string;
  cityId: string | null;
  q: string;
  filters: CatalogFilters;
  sort: CatalogSort | "";
  limit: number;
  purchasableOnly?: boolean;
  cursor: string | null;
  catalogVersion: string | null;
};

export class CatalogChangedError extends Error {
  constructor(readonly catalogVersion: string | null) {
    super("Catalog snapshot changed");
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function isText(value: unknown): value is string {
  return typeof value === "string" && value.trim().length > 0;
}

function isStringList(value: unknown): value is string[] {
  return Array.isArray(value) && value.every(isText);
}

function isDate(value: unknown): value is string {
  return typeof value === "string" && Number.isFinite(Date.parse(value));
}

function isProduct(value: unknown, category: string): value is Product {
  if (!isRecord(value)) return false;
  const { priceKzt, availability } = value;

  return (
    isText(value.sku) && value.category === category && isText(value.title) &&
    (value.manufacturerCode === null || typeof value.manufacturerCode === "string") &&
    isText(value.url) && isStringList(value.images) &&
    (priceKzt === null || (typeof priceKzt === "number" && Number.isSafeInteger(priceKzt) && priceKzt >= 0)) &&
    (availability === "local" || availability === "delivery" || availability === "national" ||
      availability === "unavailable" || availability === "unknown") &&
    isStringList(value.cities) && isDate(value.observedAt) &&
    typeof value.selectable === "boolean" && typeof value.canMarkOwned === "boolean" &&
    (value.reason === null || typeof value.reason === "string") &&
    (value.estimateOnly === undefined || typeof value.estimateOnly === "boolean") &&
    (value.reviewRequired === undefined || typeof value.reviewRequired === "boolean") &&
    (value.specs === undefined || (isRecord(value.specs) && Object.values(value.specs).every(isText)))
  );
}

function isCatalogPage(value: unknown, category: string): value is CatalogPage {
  return (
    isRecord(value) && isText(value.catalogVersion) && isDate(value.observedAt) &&
    Array.isArray(value.items) && value.items.every((item) => isProduct(item, category)) &&
    Array.isArray(value.filters) &&
    value.filters.every((filter: unknown) => isRecord(filter) && isText(filter.id) && isStringList(filter.values)) &&
    new Set(value.filters.map((filter) => filter.id)).size === value.filters.length &&
    (value.nextCursor === null || isText(value.nextCursor))
  );
}

export async function loadCatalogPage(query: CatalogQuery, signal: AbortSignal): Promise<CatalogPage> {
  const params = new URLSearchParams({ category: query.category, limit: String(query.limit) });
  if (query.cityId !== null) params.set("cityId", query.cityId);
  if (query.purchasableOnly) params.set("purchasableOnly", "true");
  if (query.q) params.set("q", query.q);
  if (Object.keys(query.filters).length > 0) params.set("filters", JSON.stringify(query.filters));
  if (query.sort) params.set("sort", query.sort);
  if (query.cursor !== null) params.set("cursor", query.cursor);
  if (query.catalogVersion !== null) params.set("catalogVersion", query.catalogVersion);

  const response = await fetch("/api/pilot/catalog?" + params, { signal });
  if (!response.ok) {
    if (response.status === 409) {
      const error: unknown = await response.json();
      if (isRecord(error) && error.code === "catalog_changed") {
        throw new CatalogChangedError(isText(error.catalogVersion) ? error.catalogVersion : null);
      }
    }
    throw new Error("Catalog request failed (" + response.status + ")");
  }

  const page: unknown = await response.json();
  if (!isCatalogPage(page, query.category)) throw new Error("Invalid catalog page");
  if (query.catalogVersion !== null && query.catalogVersion !== page.catalogVersion) {
    throw new CatalogChangedError(page.catalogVersion);
  }
  return page;
}
