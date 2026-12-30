"""Rebuild cooling QA rows from fresh White Wind observations before admission."""

import argparse
import datetime
import hashlib
import json
import shutil
import subprocess
from collections import defaultdict
from html.parser import HTMLParser
from pathlib import Path
from urllib.parse import urlsplit


class Card(HTMLParser):
    void = set("area base br col embed hr img input link meta param source track wbr".split())

    def __init__(self):
        super().__init__()
        self.stack = []
        self.fields = []
        self.product = None
        self.title = None
        self.canonical = None

    def handle_starttag(self, tag, attributes):
        attrs = dict(attributes)
        classes = set(attrs.get("class", "").split())
        if tag == "link" and attrs.get("rel") == "canonical":
            self.canonical = attrs.get("href")
        if self.product is None and "bx-catalog-element" in classes and attrs.get("data-product"):
            self.product = json.loads(attrs["data-product"])
        if tag in self.void:
            return
        section = self.stack[-1][2] if self.stack else "offer"
        if "bx-short-desc__item" in classes:
            section = "summary"
        if attrs.get("data-tab-content") == "characteristics":
            section = "specification"
        role = None
        if tag == "h1":
            role = "title"
        elif "dotted-item__title" in classes:
            role = "name"
        elif "dotted-item__value" in classes:
            role = "value"
        self.stack.append((tag, role, section, []))

    def handle_data(self, data):
        for _, role, _, parts in reversed(self.stack):
            if role:
                parts.append(data)
                break

    def handle_endtag(self, tag):
        for i in range(len(self.stack) - 1, -1, -1):
            if self.stack[i][0] != tag:
                continue
            closing = self.stack[i:]
            del self.stack[i:]
            for _, role, section, parts in reversed(closing):
                value = " ".join(" ".join(parts).split())
                if role == "title":
                    self.title = value
                elif role == "name":
                    self.fields.append(dict(section=section, order=len(self.fields) + 1, name=value, value=None))
                elif role == "value" and self.fields and self.fields[-1]["value"] is None:
                    self.fields[-1]["value"] = value
            break


def audit(url, body, columns, expected):
    card = Card()
    card.feed(body.decode("utf-8"))
    card.close()
    if card.canonical != url or not card.title or not card.product or not card.product.get("item_id") or not card.fields:
        raise ValueError("unrecognized or redirected card")
    if any(field["value"] is None or not field["name"] for field in card.fields):
        raise ValueError("unpaired source field")
    labels = defaultdict(set)
    for field in card.fields:
        labels[field["name"].removesuffix(":").rstrip()].add(field["value"])
    product = card.product
    price = product.get("price")
    values = {"A": url, "B": card.title, "C": "null" if price is None else str(price),
              "D": product.get("item_variant")}
    ambiguous = {}
    for column, label in columns.items():
        options = labels.get(label, set())
        if len(options) == 1:
            values[column] = next(iter(options))
        elif options:
            ambiguous[column] = sorted(options)
    return {
        "sha256": hashlib.sha256(body).hexdigest(),
        "sku": str(product["item_id"]),
        "brand": product.get("item_brand"),
        "retailer_variant": product.get("item_variant"),
        "price": price,
        "city_stock": "unverified",
        "fields": card.fields,
        "values": values,
        "ambiguous": ambiguous,
        "unmapped_labels": sorted(labels.keys() - set(columns.values())),
        "diff": {key: [expected.get(key), values.get(key)] for key in columns
                 if expected.get(key) != values.get(key) or key in ambiguous},
    }


def fetch(curl, url):
    target = urlsplit(url)
    if target.scheme != "https" or target.netloc != "shop.kz" or not target.path.startswith("/offer/"):
        raise ValueError("expected an HTTPS White Wind offer URL")
    result = subprocess.run([curl, "--fail", "--silent", "--show-error", "--max-time", "25",
                             "--max-filesize", "5000000", "--user-agent", "Mozilla/5.0", url],
                            capture_output=True, check=True)
    return result.stdout


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("baseline", type=Path, help="Local cooling-source-baseline.json")
    parser.add_argument("output", type=Path, help="New local output outside Git")
    args = parser.parse_args()
    if args.output.resolve().is_relative_to(Path(__file__).resolve().parents[3]):
        parser.error("output must be outside the repository")
    curl = shutil.which("curl.exe") or shutil.which("curl")
    if not curl:
        parser.error("curl is required")
    baseline = json.loads(args.baseline.read_bytes())
    columns = baseline["columns"]
    products = baseline["products"]
    if len(columns) != 155 or len(set(columns.values())) != 155 or len(products) != 20:
        parser.error("expected 20 cooling URLs and 155 unique column headers")
    if len({item["values"]["A"] for item in products}) != len(products):
        parser.error("duplicate input URL")
    with args.output.open("x", encoding="utf-8") as output:
        for item in products:
            url = item["values"]["A"]
            observed = datetime.datetime.now(datetime.timezone.utc).isoformat()
            try:
                record = audit(url, fetch(curl, url), columns, item["values"])
                record["status"] = "observed" if record["sku"] == item["sku"] else "sku_changed"
            except (subprocess.CalledProcessError, ValueError) as error:
                record = {"status": "unavailable", "reason": str(error)}
            record.update(row=item["row"], url=url, observed_at=observed)
            output.write(json.dumps(record, ensure_ascii=False) + "\n")


if __name__ == "__main__":
    main()
