#!/usr/bin/env python3
"""Export masked test cases from the original tool's SQLite database.

For each sampled profile / reservation it writes:
  testdata/samples/<kind>/<srcId>.xml          OXI input (card numbers masked)
  testdata/legacy/<kind>/<srcId>.post.json     body the ORIGINAL tool posted on create
  testdata/legacy/reservation/<srcId>.put.json last successful reservation PUT (if any)

The database is opened read-only. Full card numbers never leave this script:
every 12-19 digit run inside card fields is replaced by X's + last 4 digits, and the
script refuses to write a file that still contains a 13-19 digit number in a card field.

Usage (Windows PowerShell, from the repository root):
  python tools/export_golden.py --db D:\\HRSMigration\\AmariPRD\\data\\data.db --profiles 40 --reservations 40
  add --anonymize to replace names, emails, phones, addresses and document numbers with
  consistent fake values (same value in XML and JSON, so mappings still line up).
"""
from __future__ import annotations

import argparse
import hashlib
import json
import re
import sqlite3
import sys
from pathlib import Path

CARD_XML = re.compile(r"(<(?:creditCardNumber|cardNumber)>)\s*(\d{8,19})(\d{4})\s*(</)")
CARD_JSON_KEYS = {"cardNumber", "creditCardNumber"}
LEFTOVER_PAN = re.compile(r"(?:creditCardNumber>|\"cardNumber\"\s*:\s*\")\s*\d{13,19}")

# Elements / JSON keys holding personal data, used only with --anonymize
PII_XML_TAGS = ["nameSur", "nameFirst", "nameMiddle", "name2", "nameOrdered", "genericName",
                "nameOnCard", "creditCardHolderName", "eAddress", "phoneNumber", "address1",
                "address2", "address3", "address4", "docNumber", "dateOfBirth",
                "mfContactFirst", "mfContactLast", "mfContactAccount", "accountID"]
PII_JSON_KEYS = {"surname", "givenName", "middleName", "alternateName", "companyName",
                 "nameOnCard", "cardHolderName", "emailAddress", "phoneNumber",
                 "addressLine", "idNumber", "birthDate", "membershipId"}


def mask_digits(d: str) -> str:
    return "X" * (len(d) - 4) + d[-4:]


def mask_xml(xml: str) -> str:
    return CARD_XML.sub(lambda m: m.group(1) + "X" * len(m.group(2)) + m.group(3) + m.group(4), xml)


def mask_json(obj):
    if isinstance(obj, dict):
        return {k: (mask_digits(v) if k in CARD_JSON_KEYS and isinstance(v, str) and v.isdigit() and len(v) >= 8
                    else mask_json(v)) for k, v in obj.items()}
    if isinstance(obj, list):
        return [mask_json(x) for x in obj]
    return obj


class Anonymizer:
    """Replaces personal values consistently: the same input always gets the same fake."""

    def __init__(self) -> None:
        self.map: dict[str, str] = {}

    def fake(self, value: str, kind: str) -> str:
        key = value.strip()
        if not key:
            return value
        if key not in self.map:
            h = hashlib.sha1(key.encode()).hexdigest()[:8]
            if kind == "eAddress" or "@" in key:
                self.map[key] = f"guest{h}@example.com"
            elif kind in ("phoneNumber",):
                self.map[key] = "+00" + str(int(h, 16))[:9]
            elif kind in ("dateOfBirth", "birthDate"):
                self.map[key] = "1980-01-01"
            else:
                self.map[key] = f"N{h.upper()}"
        return self.map[key]

    def xml(self, xml: str) -> str:
        for tag in PII_XML_TAGS:
            pat = re.compile(rf"(<{tag}>)([^<]*)(</{tag}>)")
            xml = pat.sub(lambda m, t=tag: m.group(1) + self.fake(m.group(2), t) + m.group(3), xml)
        return xml

    def json(self, obj, key: str = ""):
        if isinstance(obj, dict):
            return {k: self.json(v, k) for k, v in obj.items()}
        if isinstance(obj, list):
            return [self.json(x, key) for x in obj]
        if isinstance(obj, str) and (key in PII_JSON_KEYS or obj.strip() in self.map):
            return self.fake(obj, key)
        return obj


def load_json(text: str):
    obj = json.loads(text)
    if isinstance(obj, str):  # some bodies were stored double-encoded
        obj = json.loads(obj)
    return obj


def write(path: Path, text: str) -> None:
    if LEFTOVER_PAN.search(text):
        sys.exit(f"Refusing to write {path}: an unmasked card number is still present.")
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")


def dump(obj) -> str:
    return json.dumps(obj, sort_keys=True, indent=2, ensure_ascii=False) + "\n"


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--db", required=True, help="path to the original tool's data.db")
    ap.add_argument("--out", default="testdata", help="output folder (default: testdata)")
    ap.add_argument("--profiles", type=int, default=40)
    ap.add_argument("--reservations", type=int, default=40)
    ap.add_argument("--anonymize", action="store_true")
    args = ap.parse_args()

    db = Path(args.db).resolve()
    con = sqlite3.connect(f"file:{db.as_posix()}?mode=ro", uri=True)
    out = Path(args.out)
    anon = Anonymizer() if args.anonymize else None

    # Mix profile types so companies, agents and groups are covered, not just guests.
    prof_sql = """
      SELECT p.SrcId, f.Content, h.Request
      FROM Profile p
      JOIN RawFile f ON f.Id = p.RawFileId
      JOIN HttpRequest h ON h.ProfileSrcId = p.SrcId
      WHERE h.RequestMethod = 'POST' AND h.EndPoint LIKE '%/crm/v1/%'
        AND h.HttpResponseCode = 200 AND h.Request LIKE ?
      GROUP BY p.SrcId ORDER BY p.SrcId LIMIT ?"""
    per_type = max(1, args.profiles // 4)
    n_prof = 0
    for pattern in ('%"profileType": "Guest"%', '%"profileType": "Company"%',
                    '%"profileType": "Agent"%', '%"profileType": "Group"%'):
        for src, xml, req in con.execute(prof_sql, (pattern, per_type)):
            body = mask_json(load_json(req))
            xml = mask_xml(xml)
            if anon:
                xml = anon.xml(xml)
                body = anon.json(body)
            write(out / "samples" / "profile" / f"{src}.xml", xml)
            write(out / "legacy" / "profile" / f"{src}.post.json", dump(body))
            n_prof += 1

    resv_sql = """
      SELECT r.SrcId, r.DstId, f.Content,
        (SELECT Request FROM HttpRequest h WHERE h.ReservationSrcId = r.SrcId
           AND h.RequestMethod = 'POST' AND h.HttpResponseCode = 200 LIMIT 1)
      FROM Reservation r JOIN RawFile f ON f.Id = r.RawFileId
      WHERE r.CreateStatus = 'Success'
      ORDER BY (f.Content LIKE '%RouteToProfile%') DESC, (f.Content LIKE '%RateService%') DESC, r.SrcId
      LIMIT ?"""
    put_sql = """
      SELECT Request FROM HttpRequest
      WHERE RequestMethod = 'PUT' AND EndPoint LIKE ? AND HttpResponseCode = 200
      ORDER BY CreateDateTime DESC LIMIT 1"""
    n_resv = 0
    for src, dst, xml, post in con.execute(resv_sql, (args.reservations,)):
        if not post:
            continue
        xml = mask_xml(xml)
        body = mask_json(load_json(post))
        put_row = con.execute(put_sql, (f"%/reservations/{dst}",)).fetchone() if dst else None
        put = mask_json(load_json(put_row[0])) if put_row else None
        if anon:
            xml = anon.xml(xml)
            body = anon.json(body)
            put = anon.json(put) if put else None
        write(out / "samples" / "reservation" / f"{src}.xml", xml)
        write(out / "legacy" / "reservation" / f"{src}.post.json", dump(body))
        if put:
            write(out / "legacy" / "reservation" / f"{src}.put.json", dump(put))
        n_resv += 1

    print(json.dumps({"profiles": n_prof, "reservations": n_resv, "out": str(out),
                      "anonymized": bool(anon)}, indent=2))


if __name__ == "__main__":
    main()
