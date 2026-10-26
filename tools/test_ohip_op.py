"""Tests of tools/ohip_op.py.  Run from the repository root:  python tools/test_ohip_op.py -v"""
from __future__ import annotations

import json
import sys
import tempfile
import unittest
import zipfile
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import ohip_op  # noqa: E402

SPEC = {
    "swagger": "2.0",
    "basePath": "/csh/v1",
    "paths": {"/hotels/{hotelId}/reservations/{reservationId}/charges": {"post": {
        "operationId": "postBillingCharges",
        "parameters": [{"name": "hotelId", "in": "path", "required": True},
                       {"name": "body", "in": "body", "schema": {"allOf": [{"$ref": "#/definitions/billing"}]}}]}}},
    "definitions": {
        "billing": {"type": "object", "properties": {"criteria": {"$ref": "#/definitions/criteria"}}},
        "criteria": {"type": "object", "properties": {
            "charges": {"type": "array", "items": {"$ref": "#/definitions/charge"}},
            "postIt": {"type": "boolean"}, "cashierId": {"type": "number"}}},
        "charge": {"type": "object", "properties": {
            "transactionCode": {"type": "string", "maxLength": 80}, "folioWindowNo": {"type": "integer"},
            "price": {"type": "object", "properties": {"amount": {"type": "number"}}}}},
    },
}

POSTMAN = {"item": [{"name": "Workflows", "item": [{"name": "Add a charge", "request": {
    "method": "POST",
    "url": {"raw": "{{HostName}}/csh/v1/hotels/{{HotelId}}/reservations/{{ReservationId}}/charges"},
    "body": {"raw": '{"criteria": {"charges": {"transactionCode": 4510, "price": {"amount": 5}}, "postIt": false, "cashierId": {{cashierId}}}}'}}}]}]}


class Fixture(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        d = Path(self.tmp.name)
        (d / "specs").mkdir()
        (d / "specs" / "csh.json").write_text(json.dumps(SPEC), encoding="utf-8")
        self.zip = d / "hospitality-api-docs-test.zip"
        with zipfile.ZipFile(self.zip, "w") as z:
            z.writestr("x/postman-collections/property/p.postman_collection.json", json.dumps(POSTMAN))
        (d / "tpl").mkdir()
        (d / "tpl" / "postBillingCharges.jsonc").write_text(
            '// from the hotel\n{"criteria": {"charges": {"transactionCode": 99902, //code\n "folioWindowNo": {{FOLIO}}}, "postIt": false}}',
            encoding="utf-8")
        (d / "decisions.md").write_text("| x | postBillingCharges needs postIt |\n| y | other |\n", encoding="utf-8")
        self.d = d

    def tearDown(self):
        self.tmp.cleanup()

    def card(self, tdir=None):
        return ohip_op.card("postBillingCharges", spec_dir=self.d / "specs", zips=[self.zip],
                            tdir=tdir or self.d / "tpl", docs=[self.d / "decisions.md"])


class TestCard(Fixture):
    def test_lenient_json(self):
        v = ohip_op.lenient_json('{"a": {{X}}, "b": "{{Y}}", // c\n "u": "http://x//y"}')
        self.assertTrue(ohip_op.is_placeholder(v["a"]) and ohip_op.is_placeholder(v["b"]))
        self.assertEqual(v["u"], "http://x//y")  # // inside a string is not a comment
        self.assertIsNone(ohip_op.lenient_json("{broken"))

    def test_norm_path(self):
        self.assertEqual(ohip_op.norm_path("{{HostName}}/csh/v1/hotels/{{H}}/reservations/{{R}}/charges?x=1"),
                         ohip_op.norm_path("/csh/v1/hotels/{hotelId}/reservations/{reservationId}/charges"))

    def test_card_flags_object_vs_array(self):
        c = self.card()
        self.assertEqual(c["status"], "verified (template)")
        self.assertEqual(len(c["samples"]), 1)
        problems = {(x["path"], x["problem"]) for x in c["differences"]}
        self.assertIn(("body.criteria.charges", "spec: array, sample: ONE object"), problems)
        self.assertIn(("body.criteria.charges.transactionCode", "spec: string, sample: number"), problems)
        self.assertIn("body.criteria.postIt", c["alwaysSent"])
        self.assertEqual(len(c["quirks"]), 1)
        self.assertTrue(any("criteria: object" in ln for ln in c["body"]))

    def test_status_without_template(self):
        empty = self.d / "none"
        empty.mkdir()
        self.assertEqual(self.card(empty)["status"], "Oracle sample")

    def test_compare_bodies(self):
        ref = ohip_op.lenient_json('{"criteria": {"charges": {"transactionCode": 1, "folioWindowNo": {{F}}}, "postIt": false}}')
        bad = {"criteria": {"charges": [{"transactionCode": "1", "folioWindowNo": 1}], "extra": 1}}
        got = dict(ohip_op.compare_bodies(ref, bad))
        self.assertEqual(got["body.criteria.charges"], "reference: object, built: array")
        self.assertEqual(got["body.criteria.postIt"], "missing in the built body")
        self.assertIn("body.criteria.extra", got)
        good = {"criteria": {"charges": {"transactionCode": "1", "folioWindowNo": 2}, "postIt": False}}
        self.assertEqual(ohip_op.compare_bodies(ref, good), [])  # number/string of a code is no shape difference

    def test_unknown_operation(self):
        with self.assertRaises(SystemExit):
            ohip_op.card("noSuchOperation", spec_dir=self.d / "specs", zips=[self.zip], tdir=self.d / "tpl", docs=[])


class TestRealRepo(unittest.TestCase):
    """The repo's own spec, zip and template: the card shows the cause of the 16d HTTP 500s."""

    def test_post_billing_charges(self):
        if not list(ohip_op.ROOT.glob("hospitality-api-docs*.zip")):
            self.skipTest("Oracle docs zip not in the repo root")
        c = ohip_op.card("postBillingCharges")
        problems = {(x["path"], x["problem"]) for x in c["differences"]}
        self.assertIn(("body.criteria.charges", "spec: array, sample: ONE object"), problems)
        self.assertEqual(c["status"], "verified (template)")
        self.assertGreater(len(c["samples"]), 3)


if __name__ == "__main__":
    unittest.main()
