import { useEffect, useState } from "react";
import {
  CatalogChangedError,
  loadCatalogPage,
  type CatalogPage,
  type CatalogQuery,
} from "../../api/catalog";

type CatalogCriteria = Omit<CatalogQuery, "cursor" | "catalogVersion">;

type PageHistory = { cursor: string | null; skus: string[] };

type Navigation = {
  cursor: string | null;
  history: PageHistory[];
  version: string | null;
};

type Result =
  | { status: "ready"; page: CatalogPage }
  | { status: "failed" }
  | { status: "changed"; version: string | null };

function firstPage(version: string | null): Navigation {
  return { cursor: null, history: [], version };
}

export function useCatalogPages(criteria: CatalogCriteria, catalogVersion: string | null) {
  const [navigation, setNavigation] = useState(() => firstPage(catalogVersion));
  const [scope, setScope] = useState({ criteria, catalogVersion });

  if (scope.criteria !== criteria || scope.catalogVersion !== catalogVersion) {
    const version = scope.catalogVersion === catalogVersion ? navigation.version : catalogVersion;
    setScope({ criteria, catalogVersion });
    setNavigation(firstPage(version));
  }
  const [latest, setLatest] = useState<{
    criteria: CatalogCriteria;
    navigation: Navigation;
    result: Result;
    facets: CatalogPage["filters"];
  }>();
  const result =
    latest?.criteria === criteria && latest.navigation === navigation ? latest.result : undefined;
  const facets = latest?.facets ?? [];

  useEffect(() => {
    const request = new AbortController();

    async function load() {
      let result: Result;
      try {
        const page = await loadCatalogPage({
          ...criteria,
          cursor: navigation.cursor,
          catalogVersion: navigation.version,
        }, request.signal);
        const seen = new Set(navigation.history.flatMap(({ skus }) => skus));
        const items = page.items.filter(({ sku }) => {
          if (seen.has(sku)) return false;
          seen.add(sku);
          return true;
        });
        const visited = navigation.history.some(({ cursor }) => cursor === page.nextCursor);
        const nextCursor = visited || page.nextCursor === navigation.cursor ? null : page.nextCursor;
        result = { status: "ready", page: { ...page, items, nextCursor } };
      } catch (error) {
        result = error instanceof CatalogChangedError
          ? { status: "changed", version: error.catalogVersion }
          : { status: "failed" };
      }
      if (!request.signal.aborted) {
        setLatest((previous) => ({
          criteria,
          navigation,
          result,
          facets: result.status === "ready" ? result.page.filters : previous?.facets ?? [],
        }));
      }
    }

    void load();
    return () => request.abort();
  }, [criteria, navigation]);

  function next() {
    if (result?.status !== "ready" || result.page.nextCursor === null) return;
    setNavigation({
      cursor: result.page.nextCursor,
      history: [...navigation.history, {
        cursor: navigation.cursor,
        skus: result.page.items.map(({ sku }) => sku),
      }],
      version: result.page.catalogVersion,
    });
  }

  function previous() {
    if (result?.status !== "ready") return;
    const last = navigation.history.at(-1);
    if (last) {
      setNavigation({
        cursor: last.cursor,
        history: navigation.history.slice(0, -1),
        version: result.page.catalogVersion,
      });
    }
  }

  function retry() {
    if (result?.status === "changed") {
      setNavigation(firstPage(result.version));
    } else if (result?.status === "failed") {
      setNavigation({ ...navigation });
    }
  }

  return { result, facets, pageNumber: navigation.history.length + 1, next, previous, retry };
}
