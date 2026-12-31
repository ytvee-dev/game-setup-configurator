import { Accordion } from "../accordion";
import { useState } from "react";
import type { Product } from "../../api/catalog";

const availabilityText: Record<Product["availability"], string> = {
  local: "В наличии",
  delivery: "Доставка из другого города",
  national: "В наличии в Казахстане",
  unavailable: "Нет в продаже",
  unknown: "Наличие уточняется",
};

const priceFormat = new Intl.NumberFormat("ru-KZ");
const dateFormat = new Intl.DateTimeFormat("ru-KZ", {
  dateStyle: "medium",
  timeStyle: "short",
  timeZone: "Asia/Almaty",
});

function webUrl(value: string) {
  try {
    const url = new URL(value);
    if ((url.protocol === "https:" || url.protocol === "http:") && !url.username && !url.password) return url.href;
  } catch {
    return undefined;
  }
}

function ProductPhoto({ source }: { source?: string }) {
  const [failed, setFailed] = useState(false);
  if (!source || failed) return <span className="catalog-no-photo">Нет фото</span>;
  return (
    <img
      src={source}
      alt=""
      loading="lazy"
      referrerPolicy="no-referrer"
      width="72"
      height="72"
      onError={() => setFailed(true)}
    />
  );
}

export function productName(title: string) {
  return title.replace(/(\d)\s*(GB|MHz)\b/gi, (_, n, unit) => n + (unit.toLowerCase() === "gb" ? " GB" : " MHz"))
    .replace(/GB\s*\/\s*(\d+ MHz)/g, "GB $1").replace(/(\d+)\s*[xх×]\s*(\d+ GB)/gi, "$1 × $2");
}

export function ProductSpecs({ specs }: Pick<Product, "specs">) {
  if (!specs || !Object.keys(specs).length) return null;
  return (
    <Accordion className="catalog-specs" title="Характеристики производителя">
      <dl>
        {Object.entries(specs).map(([name, value]) => (
          <div key={name}>
            <dt>{name}</dt>
            <dd>{value}</dd>
          </div>
        ))}
      </dl>
    </Accordion>
  );
}

export function ProductCard({ product, onChoose, replaceOwned }: {
  product: Product;
  replaceOwned?: boolean;
  onChoose: (product: Product, owned: boolean) => void;
}) {
  const photo = product.images.map(webUrl).find(Boolean);
  const url = webUrl(product.url);
  const status = product.estimateOnly && product.availability === "unknown"
    ? "Наличие не проверено"
    : availabilityText[product.availability];
  const estimate = product.estimateOnly || product.priceKzt === null;
  const selectLabel = replaceOwned === undefined
    ? (estimate ? "Добавить в смету" : "Добавить")
    : (estimate ? "Заменить в смете" : "Заменить");
  const ownedLabel = replaceOwned ? "Заменить свою деталь" : "Уже есть";

  return (
    <li className="catalog-product">
      <ProductPhoto key={photo} source={photo} />
      <div className="catalog-product-info">
        <h3>{productName(product.title)}</h3>
        <p>Артикул {product.sku}{product.manufacturerCode && " · " + product.manufacturerCode}</p>
        <p className="catalog-price">
          {product.priceKzt === null
            ? "Цена уточняется"
            : (product.estimateOnly ? "Ориентировочно " : "") + priceFormat.format(product.priceKzt) + " ₸"}
        </p>
        <p>{status}</p>
        {product.reason && product.reason !== status && <p>{product.reason}</p>}
        {product.reviewRequired && <p>Характеристики требуют сверки с производителем</p>}
        <ProductSpecs specs={product.specs} />
        <p className="catalog-observed">
          Данные на <time dateTime={product.observedAt}>{dateFormat.format(new Date(product.observedAt))}</time>
          {" (время Казахстана)"}
        </p>
        {url && <a href={url} target="_blank" rel="noreferrer">Карточка «Белого Ветра»</a>}
        <div className="catalog-controls">
          <button
            type="button"
            hidden={replaceOwned === true}
            disabled={!product.selectable || product.priceKzt === 0 || product.availability === "unavailable"}
            aria-label={selectLabel + ": " + product.title + ", " + product.sku}
            onClick={() => onChoose(product, false)}
          >
            {selectLabel}
          </button>
          <button
            type="button"
            hidden={replaceOwned === false}
            disabled={!product.canMarkOwned}
            aria-label={ownedLabel + ": " + product.title + ", " + product.sku}
            onClick={() => onChoose(product, true)}
          >
            {ownedLabel}
          </button>
        </div>
      </div>
    </li>
  );
}
