export type CatalogCity = {
  id: string;
  name: string;
};

export type CatalogIndex = {
  catalogVersion: string;
  observedAt: string;
  categories: string[];
  cities: CatalogCity[];
};

function isNonEmptyString(value: unknown): value is string {
  return typeof value === "string" && value.trim().length > 0;
}

function isCity(value: unknown): value is CatalogCity {
  return (
    typeof value === "object" &&
    value !== null &&
    "id" in value &&
    isNonEmptyString(value.id) &&
    "name" in value &&
    isNonEmptyString(value.name)
  );
}

function isCatalogIndex(value: unknown): value is CatalogIndex {
  return (
    typeof value === "object" &&
    value !== null &&
    "catalogVersion" in value &&
    isNonEmptyString(value.catalogVersion) &&
    "observedAt" in value &&
    typeof value.observedAt === "string" &&
    Number.isFinite(Date.parse(value.observedAt)) &&
    "categories" in value &&
    Array.isArray(value.categories) &&
    value.categories.every(isNonEmptyString) &&
    "cities" in value &&
    Array.isArray(value.cities) &&
    value.cities.length > 0 &&
    value.cities.every(isCity) &&
    new Set(value.cities.map((city) => city.id)).size === value.cities.length
  );
}

export async function loadCatalogIndex(signal: AbortSignal): Promise<CatalogIndex> {
  const response = await fetch("/api/pilot/catalog", { signal });
  if (!response.ok) {
    throw new Error(`Catalog index request failed (${response.status})`);
  }

  const index: unknown = await response.json();
  if (!isCatalogIndex(index)) {
    throw new Error("Invalid catalog index");
  }

  return index;
}
