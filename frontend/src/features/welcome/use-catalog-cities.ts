import { useEffect, useState } from "react";
import { loadCatalogIndex, type CatalogCity } from "../../api/catalog-index";

export type CityList =
  | { status: "loading" }
  | { status: "failed" }
  | { status: "ready"; cities: CatalogCity[] };

export function useCatalogCities() {
  const [attempt, setAttempt] = useState(0);
  const [list, setList] = useState<CityList>({ status: "loading" });

  useEffect(() => {
    const request = new AbortController();

    async function loadCities() {
      try {
        const { cities } = await loadCatalogIndex(request.signal);
        if (!request.signal.aborted) setList({ status: "ready", cities });
      } catch {
        if (!request.signal.aborted) setList({ status: "failed" });
      }
    }

    void loadCities();
    return () => request.abort();
  }, [attempt]);

  function retryLoad() {
    if (list.status !== "failed") return;
    setList({ status: "loading" });
    setAttempt((previous) => previous + 1);
  }

  return {
    list,
    retryLoad,
    showRetry: list.status === "failed" || (list.status === "loading" && attempt > 0),
  };
}
