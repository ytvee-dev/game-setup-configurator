import importlib.util
import unittest
from pathlib import Path


loader = importlib.util.spec_from_file_location("cooling_audit", Path(__file__).with_name("audit-cooling.py"))
audit = importlib.util.module_from_spec(loader)
loader.loader.exec_module(audit)


class CoolingAuditTest(unittest.TestCase):
    def test_grouped_values_and_conflicts(self):
        url = "https://shop.kz/offer/fixture/"
        html = f"""
        <link rel="canonical" href="{url}">
        <h1>Fixture cooler</h1>
        <div class="bx-catalog-element" data-product='{{"item_id":42,"price":0}}'></div>
        <div class="bx-short-desc__item dotted-item">
          <div class="dotted-item__title">Socket:</div>
          <div class="dotted-item__value"><a>AM4</a>, <a>AM5</a></div>
        </div>
        <div data-tab-content="characteristics">
          <dt class="dotted-item__title">Socket</dt><dd class="dotted-item__value">AM4 , AM5</dd>
          <dt class="dotted-item__title">Flow</dt><dd class="dotted-item__value">63,4 CFM</dd>
          <dt class="dotted-item__title">Voltage</dt><dd class="dotted-item__value">7 В, 12 В</dd>
          <dt class="dotted-item__title">Voltage</dt><dd class="dotted-item__value">12 В</dd>
          <dt class="dotted-item__title">Extra</dt><dd class="dotted-item__value"></dd>
        </div>
        """.encode()
        result = audit.audit(url, html, {"BK": "Socket", "BC": "Voltage", "DZ": "Flow"},
                             {"BK": "AM4 , AM5", "BC": "7 В, 12 В", "DZ": "63,4 CFM"})
        self.assertEqual(result["values"]["BK"], "AM4 , AM5")
        self.assertEqual(result["values"]["DZ"], "63,4 CFM")
        self.assertEqual(result["ambiguous"], {"BC": ["12 В", "7 В, 12 В"]})
        self.assertEqual(result["diff"], {"BC": ["7 В, 12 В", None]})
        self.assertEqual(result["fields"][0]["section"], "summary")
        self.assertEqual(result["fields"][-1]["value"], "")
        self.assertEqual(result["unmapped_labels"], ["Extra"])
        self.assertEqual(result["price"], 0)

    def test_rejects_non_product_page(self):
        with self.assertRaisesRegex(ValueError, "unrecognized"):
            audit.audit("https://shop.kz/offer/fixture/", b"<h1>Not found</h1>", {}, {})


if __name__ == "__main__":
    unittest.main()
