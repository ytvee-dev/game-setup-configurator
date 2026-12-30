#!/usr/bin/env python3
import runpy
import unittest

snapshot = runpy.run_path("deploy/catalog-check.py")["snapshot"]


class CatalogTests(unittest.TestCase):
    def test_pagination_and_loss(self):
        complete = snapshot(self.reader())
        self.assertEqual(complete["count"], 2)
        self.assertNotEqual(snapshot(self.reader("truncated")), complete)
        self.assertNotEqual(snapshot(self.reader("changed")), complete)

    def test_rejects_bad_pages(self):
        for fault in ("duplicate", "loop", "version", "incomplete"):
            with self.subTest(fault=fault), self.assertRaises((ValueError, KeyError)):
                snapshot(self.reader(fault))

    @staticmethod
    def reader(fault=None):
        entry = dict(catalogVersion="v1", observedAt="2026-01-01", categories=["gpu"], cities=[])

        def read(params):
            if not params:
                return entry
            second = "cursor" in params
            sku = "B" if second and fault != "duplicate" else "A"
            title = "Changed" if second and fault == "changed" else "Product"
            item = dict(sku=sku, category="gpu", title=title, url="https://example.invalid",
                        manufacturerCode=None, images=[], priceKzt=1000, availability="unknown",
                        cities=[], observedAt=entry["observedAt"], selectable=False,
                        canMarkOwned=True, reason=None)
            if second and fault == "incomplete":
                del item["priceKzt"]
            return dict(
                catalogVersion="v2" if second and fault == "version" else "v1",
                observedAt=entry["observedAt"],
                items=[item],
                nextCursor="again" if fault != "truncated" and (not second or fault == "loop") else None,
            )

        return read


if __name__ == "__main__":
    unittest.main()
