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

export function ProductCard({ product, onChoose }: {
  product: Product;
  onChoose: (product: Product, owned: boolean) => void;
}) {
  const photo = product.images.map(webUrl).find(Boolean);
  const url = webUrl(product.url);
  const status = availabilityText[product.availability];

  return (
    <li className="catalog-product">
      <ProductPhoto key={photo} source={photo} />
      <div className="catalog-product-info">
        <h3>{product.title}</h3>
        <p>Артикул {product.sku}{product.manufacturerCode && " · " + product.manufacturerCode}</p>
        <p className="catalog-price">
          {product.priceKzt === null ? "Цена уточняется" : priceFormat.format(product.priceKzt) + " ₸"}
        </p>
        <p>{status}</p>
        {product.reason && product.reason !== status && <p>{product.reason}</p>}
        <p className="catalog-observed">
          Данные на <time dateTime={product.observedAt}>{dateFormat.format(new Date(product.observedAt))}</time>
          {" (время Казахстана)"}
        </p>
        {url && <a href={url} target="_blank" rel="noreferrer">Карточка «Белого Ветра»</a>}
        <div className="catalog-controls">
          <button
            type="button"
            disabled={!product.selectable}
            aria-label={"К покупке: " + product.title + ", " + product.sku}
            onClick={() => onChoose(product, false)}
          >
            К покупке
          </button>
          <button
            type="button"
            disabled={!product.canMarkOwned}
            aria-label={"Уже есть: " + product.title + ", " + product.sku}
            onClick={() => onChoose(product, true)}
          >
            Уже есть
          </button>
        </div>
      </div>
    </li>
  );
}
