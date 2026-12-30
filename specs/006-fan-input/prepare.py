"""Rebuild and verify historical fan rows for the catalogue review queue."""

import argparse
import csv
import json
from pathlib import Path


IDENTITY_HEADERS = ["url", "title", "price", "variant"]
MANUFACTURER_CODE = {"код производителя", "артикул производителя"}


def project(card, headers):
    products = json.loads(card["product"])
    if card["result"] != "captured" or len(products) != 1:
        raise ValueError(f"{card['url']}: expected one captured product")
    product = products[0]
    fields = {}
    for field in json.loads(card["fields"]):
        label = field["name"].strip().removesuffix(":").strip()
        value = field["value"]
        if label in fields and fields[label] != value:
            raise ValueError(f"{card['url']}: conflicting values for {label}")
        fields[label] = value
    unknown = fields.keys() - set(headers[4:])
    if unknown:
        raise ValueError(f"{card['url']}: no QA column for {sorted(unknown)}")
    price = product["price"]
    values = [card["url"], card["title"], "null" if price is None else str(price), product["item_variant"]]
    values.extend(fields.get(label, "") for label in headers[4:])
    return product, fields, values


def prepare(archive, qa, reviewed):
    headers, *expected = qa
    if headers[:4] != IDENTITY_HEADERS or len(headers) != 155 or len(set(headers)) != len(headers):
        raise ValueError("unexpected QA headers")
    if len(expected) != 20 or len({row[0] for row in expected}) != 20:
        raise ValueError("expected 20 unique QA URLs")
    urls = {row[0] for row in expected}
    cards = {}
    for card in archive:
        url = card["url"]
        if url in urls:
            if url in cards:
                raise ValueError(f"{url}: duplicate archive capture")
            cards[url] = card
    if cards.keys() != urls:
        raise ValueError("archive is missing a QA URL")
    fresh = {row["retailer"]["url"]: row for row in reviewed}
    if len(reviewed) != len(fresh) or fresh.keys() != urls:
        raise ValueError("fresh observations must cover exactly the QA URLs")
    result = []
    for row in expected:
        url = row[0]
        card = cards[url]
        product, fields, values = project(card, headers)
        if row != values:
            raise ValueError(f"{url}: regenerated values differ from QA")
        observed = fresh[url]
        live = observed["retailer"]
        sku = str(product["item_id"])
        if observed["sku"] != sku:
            raise ValueError(f"{url}: fresh evidence refers to another SKU")
        reasons = []
        if product["item_category_id"] != "13807":
            reasons.append("outside_case_fan_scope")
        if live.get("sku") != sku or live.get("variant") != product["item_variant"]:
            reasons.append("live_identity_not_confirmed")
        identity = {k.casefold(): v for k, v in fields.items()}
        if not any(identity.get(key) not in (None, "", "-", "—", "–") for key in MANUFACTURER_CODE):
            reasons.append("retailer_manufacturer_code_missing")
        if identity.get("ревизия") in (None, "", "-", "—", "–"):
            reasons.append("retailer_hardware_revision_missing")
        # A retrieved official page is evidence for review, not an accepted passport.
        reasons.append("official_passport_not_validated_by_catalogue")
        result.append({
            "sku": sku,
            "variant": product["item_variant"],
            "archive_checked_at": card["observed_at"],
            "archive_sha256": card["sha256"],
            "review_reasons": reasons,
            "fresh_evidence": observed,
            "retailer_fields": dict(zip(headers, values, strict=True)),
        })
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archive", type=Path)
    parser.add_argument("qa", type=Path)
    parser.add_argument("fresh_evidence", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    with args.archive.open(encoding="utf-8-sig", newline="") as archive, args.qa.open(
        encoding="utf-8-sig", newline=""
    ) as qa:
        evidence = json.loads(args.fresh_evidence.read_text(encoding="utf-8-sig"))
        rows = prepare(csv.DictReader(archive), list(csv.reader(qa)), evidence)
    with args.output.open("x", encoding="utf-8") as output:
        json.dump({"review_queue": rows, "admitted": []}, output, ensure_ascii=False, indent=2)
        output.write("\n")


if __name__ == "__main__":
    main()
