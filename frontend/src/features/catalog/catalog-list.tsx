import { useMemo, useRef, useState } from "react";
import type { CatalogFilters, CatalogSort, Product } from "../../api/catalog";
import { ProductCard } from "./product-card";
import { useCatalogPages } from "./use-catalog-pages";
import "./catalog.css";

type CatalogListProps = {
  category: string;
  cityId: string | null;
  catalogVersion?: string | null;
  onChoose: (selection: { sku: string; owned: boolean }) => void;
};

type Search = { q: string; sort: CatalogSort | ""; filters: CatalogFilters };

const emptySearch: Search = { q: "", sort: "", filters: {} };
const filterLabels: Record<string, string> = { brand: "Бренд", availability: "Наличие", price: "Цена" };

function facetOptions(facets: { id: string; values: string[] }[], filters: CatalogFilters) {
  const options = new Map(facets.map(({ id, values }) => [id, new Set(values)]));
  for (const [id, values] of Object.entries(filters)) {
    options.set(id, new Set([...(options.get(id) ?? []), ...values]));
  }
  return [...options];
}

export function CatalogList({ category, ...props }: CatalogListProps) {
  return <CategoryCatalog key={category} category={category} {...props} />;
}

function CategoryCatalog({ category, cityId, catalogVersion = null, onChoose }: CatalogListProps) {
  const searchInput = useRef<HTMLInputElement>(null);
  const [draft, setDraft] = useState(emptySearch);
  const [search, setSearch] = useState(emptySearch);
  const criteria = useMemo(() => ({ ...search, category, cityId, limit: 15 }), [search, category, cityId]);
  const pages = useCatalogPages(criteria, catalogVersion);
  const result = pages.result;
  const page = result?.status === "ready" ? result.page : null;
  const filters = facetOptions(pages.facets, draft.filters);
  const canGoPrevious = page !== null && pages.pageNumber > 1;
  const canGoNext = page !== null && page.nextCursor !== null;

  function toggleFilter(id: string, value: string, selected: boolean) {
    const nextFilters = new Map(Object.entries(draft.filters));
    const values = new Set(nextFilters.get(id));
    if (selected) values.add(value);
    else values.delete(value);
    if (values.size > 0) nextFilters.set(id, [...values]);
    else nextFilters.delete(id);
    setDraft({ ...draft, filters: Object.fromEntries(nextFilters) });
  }

  function reset() {
    setDraft(emptySearch);
    setSearch({ ...emptySearch });
  }

  function retry() {
    searchInput.current?.focus();
    pages.retry();
  }

  function choose(product: Product, owned: boolean) {
    onChoose({ sku: product.sku, owned });
  }

  let status = "Загружаем каталог…";
  if (page) status = page.items.length ? "Страница " + pages.pageNumber : "Товары не найдены";
  if (result?.status === "failed") status = "Не удалось загрузить каталог";
  if (result?.status === "changed") status = "Каталог обновился. Загрузите список заново";

  return (
    <section className="catalog-list" aria-label="Каталог комплектующих">
      <form className="catalog-form" aria-label="Поиск и фильтры" onSubmit={(event) => {
        event.preventDefault();
        setSearch({ ...draft, q: draft.q.trim() });
      }}>
        <label>
          Название или артикул
          <input ref={searchInput} type="search" value={draft.q} onChange={(event) => setDraft({ ...draft, q: event.target.value })} />
        </label>
        <label>
          Сортировка
          <select value={draft.sort} onChange={(event) => {
            const sort = event.target.value;
            if (sort === "" || sort === "priceAsc" || sort === "priceDesc") setDraft({ ...draft, sort });
          }}>
            <option value="">По артикулу</option>
            <option value="priceAsc">Сначала дешевле</option>
            <option value="priceDesc">Сначала дороже</option>
          </select>
        </label>
        {filters.length > 0 && (
          <details className="catalog-filters">
            <summary>Фильтры</summary>
            {filters.map(([id, values]) => (
              <fieldset key={id}>
                <legend>{Object.hasOwn(filterLabels, id) ? filterLabels[id] : id}</legend>
                {[...values].map((value) => (
                  <label className="catalog-option" key={value}>
                    <input
                      type="checkbox"
                      checked={Object.hasOwn(draft.filters, id) && draft.filters[id]?.includes(value) === true}
                      onChange={(event) => toggleFilter(id, value, event.target.checked)}
                    />
                    {value}
                  </label>
                ))}
              </fieldset>
            ))}
          </details>
        )}
        <div className="catalog-controls">
          <button type="submit">Найти</button>
          <button type="button" onClick={reset}>Сбросить</button>
        </div>
      </form>

      <p className="catalog-status" role="status">{status}</p>
      {result?.status === "failed" && <button type="button" onClick={retry}>Повторить</button>}
      {result?.status === "changed" && <button type="button" onClick={retry}>Обновить каталог</button>}
      {page && page.items.length > 0 && (
        <ul className="catalog-products">
          {page.items.map((product) => <ProductCard key={product.sku} product={product} onChoose={choose} />)}
        </ul>
      )}
      <nav aria-label="Страницы каталога" className="catalog-controls">
        <button type="button" aria-disabled={!canGoPrevious} onClick={pages.previous}>Назад</button>
        <button type="button" aria-disabled={!canGoNext} onClick={pages.next}>Дальше</button>
      </nav>
    </section>
  );
}
