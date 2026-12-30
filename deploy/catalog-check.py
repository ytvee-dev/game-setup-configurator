#!/usr/bin/env python3
import hashlib
import json
import subprocess
import sys
from urllib.parse import urlencode


def nonempty(value):
    return isinstance(value, str) and bool(value.strip())


def snapshot(read):
    entry = read({})
    version = entry["catalogVersion"]
    categories = entry["categories"]
    if (
        not nonempty(version)
        or not nonempty(entry["observedAt"])
        or not isinstance(entry["cities"], list)
        or not isinstance(categories, list)
        or not categories
        or not all(map(nonempty, categories))
        or len(set(categories)) != len(categories)
    ):
        raise ValueError("invalid catalog metadata")

    products = {}
    for category in categories:
        params = {"category": category, "catalogVersion": version}
        cursors = set()
        while True:
            page = read(params)
            items = page["items"]
            cursor = page["nextCursor"]
            if (
                page["catalogVersion"] != version
                or page["observedAt"] != entry["observedAt"]
                or not isinstance(items, list)
                or (cursor is not None and (not nonempty(cursor) or cursor in cursors or not items))
            ):
                raise ValueError("invalid catalog page or cursor")
            for item in items:
                sku = item["sku"]
                if (
                    not nonempty(sku)
                    or sku in products
                    or item["category"] != category
                    or not all(nonempty(item[field]) for field in ("title", "url", "availability", "observedAt"))
                    or not all(isinstance(item[field], bool) for field in ("selectable", "canMarkOwned"))
                    or not all(isinstance(item[field], list) for field in ("images", "cities"))
                    or not all(field in item for field in ("manufacturerCode", "priceKzt", "reason"))
                ):
                    raise ValueError("incomplete or duplicate catalog item")
                products[sku] = item
            if cursor is None:
                break
            cursors.add(cursor)
            params["cursor"] = cursor
    if not products or read({}) != entry:
        raise ValueError("empty catalog or catalog changed during traversal")
    canonical = json.dumps([entry, products], sort_keys=True, separators=(",", ":"), ensure_ascii=False)
    return {"version": version, "count": len(products), "sha256": hashlib.sha256(canonical.encode()).hexdigest()}


def main(command):
    def read(params):
        url = "http://127.0.0.1:8080/api/pilot/catalog"
        if params:
            url += "?" + urlencode(params)
        return json.loads(subprocess.check_output([*command, url], timeout=15))

    try:
        print(json.dumps(snapshot(read), sort_keys=True))
    except (ValueError, KeyError, TypeError, subprocess.SubprocessError):
        sys.exit("Catalog snapshot failed validation.")


if __name__ == "__main__":
    main(sys.argv[1:])
