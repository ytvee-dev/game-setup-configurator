import { Accordion } from "../accordion";
import { useLayoutEffect, useMemo, useRef, useState } from "react";
import type { CatalogFilters, CatalogSort, Product } from "../../api/catalog";
import { ProductCard } from "./product-card";
import { useCatalogPages } from "./use-catalog-pages";
import "./catalog.css";

type CatalogListProps = {
  replaceOwned?: boolean;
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

function CategoryCatalog({ replaceOwned, category, cityId, catalogVersion = null, onChoose }: CatalogListProps) {
  const searchInput = useRef<HTMLInputElement>(null);
  const [draft, setDraft] = useState(emptySearch);
  const [search, setSearch] = useState(emptySearch);
  const [showUnavailable, setShowUnavailable] = useState(replaceOwned === true);
  const criteria = useMemo(() => ({
    ...search, category, cityId, limit: 15, purchasableOnly: !showUnavailable,
  }), [search, category, cityId, showUnavailable]);
  const pages = useCatalogPages(criteria, catalogVersion);
  const result = pages.result;
  const page = result?.status === "ready" ? result.page : null;
  const filters = facetOptions(pages.facets, draft.filters);
  const canGoPrevious = page !== null && pages.pageNumber > 1;
  const canGoNext = page !== null && page.nextCursor !== null;

  const heading = useRef<HTMLParagraphElement>(null);
  const navigating = useRef(false);
  useLayoutEffect(() => {
    if (!result || !navigating.current) return;
    navigating.current = false;
    heading.current?.focus({ preventScroll: true });
    heading.current?.scrollIntoView({ block: "start" });
  }, [result]);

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
    setShowUnavailable(replaceOwned === true);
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
        {replaceOwned !== false && (
          <label className="catalog-option">
            <input type="checkbox" checked={showUnavailable}
              onChange={(event) => setShowUnavailable(event.currentTarget.checked)} />
            Показывать отсутствующие
          </label>
        )}
        {filters.length > 0 && (
          <Accordion className="catalog-filters" title="Фильтры">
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
          </Accordion>
        )}
        <div className="catalog-controls">
          <button type="submit">Найти</button>
          <button type="button" onClick={reset}>Сбросить</button>
        </div>
      </form>

      <p ref={heading} tabIndex={-1} className="catalog-status" role="status">{status}</p>
      {result?.status === "failed" && <button type="button" onClick={retry}>Повторить</button>}
      {result?.status === "changed" && <button type="button" onClick={retry}>Обновить каталог</button>}
      {page && page.items.length > 0 && (
        <ul className="catalog-products">
          {page.items.map((product) => <ProductCard replaceOwned={replaceOwned} key={product.sku} product={product} onChoose={choose} />)}
        </ul>
      )}
      <nav aria-label="Страницы каталога" className="catalog-controls">
        <button type="button" disabled={!canGoPrevious} onClick={() => { navigating.current = true; pages.previous(); }}>Назад</button>
        <span>Стр. {pages.pageNumber}</span>
        <button type="button" disabled={!canGoNext} onClick={() => { navigating.current = true; pages.next(); }}>Дальше</button>
      </nav>
    </section>
  );
}
