#!/usr/bin/env python3
"""Print the "API card" of one OHIP operation, so a request body is built from a known-working
sample and not from the Swagger spec alone (docs/ohip-templates/README.md, decisions.md
2026-10-26: the spec documents postBillingCharges `charges` as an array; OPERA wants one object).

The card shows, for an operation ID:
  - the spec: file, method, path, parameters and the request body as a compact tree;
  - the hotel's templates (docs/ohip-templates/<operationId>.jsonc) and Oracle's samples (the
    Postman collections in the repo-root hospitality-api-docs-*.zip), matched by method + path;
  - where a sample differs from the spec (array vs object, number vs string, fields the spec
    lacks) and the fields every sample sends;
  - the known quirks: lines of docs/decisions.md, ohip-operations.md and cli-contract.md that
    name the operation;
  - the status: verified (a template) / Oracle sample / spec only, unverified.

--compare <file> checks a body the tool built (a dry-run request file {operation, body, ...} or a
plain body) against the template, else the first Oracle sample: exit 1 when the structure differs.
Read-only: no network, no change to any file.

Usage (from the repository root):
  python tools/ohip_op.py <operationId> [--compare request.json] [--depth N] [--json]
"""
from __future__ import annotations

import argparse
import json
import re
import sys
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SPECS = ROOT / "docs" / "ohip-specs"
TEMPLATES = ROOT / "docs" / "ohip-templates"
QUIRK_DOCS = [ROOT / "docs" / n for n in ("decisions.md", "ohip-operations.md", "cli-contract.md")]

# A {{placeholder}}: any scalar. Unquoted ones become this marker string when a body is parsed.
PLACEHOLDER = "\u0000placeholder"


# ---- lenient JSON (templates and Postman bodies: // comments, {{placeholders}}) ----

def lenient_json(text: str):
    """Parses JSON with // comments and {{placeholders}} (quoted or not); None when it cannot."""
    out, i, in_str = [], 0, False
    while i < len(text):
        c = text[i]
        if in_str:
            out.append(c)
            if c == "\\" and i + 1 < len(text):
                out.append(text[i + 1])
                i += 1
            elif c == '"':
                in_str = False
        elif c == '"':
            in_str = True
            out.append(c)
        elif text.startswith("//", i):
            while i < len(text) and text[i] != "\n":
                i += 1
            continue
        elif text.startswith("{{", i):
            end = text.find("}}", i)
            if end < 0:
                return None
            out.append(json.dumps(PLACEHOLDER))
            i = end + 2
            continue
        else:
            out.append(c)
        i += 1
    try:
        return json.loads("".join(out))
    except json.JSONDecodeError:
        return None


def is_placeholder(v) -> bool:
    return isinstance(v, str) and (v == PLACEHOLDER or bool(re.fullmatch(r"\{\{[^}]*\}\}", v.strip())))


# ---- spec ----

def find_operation(op_id: str, spec_dir: Path = SPECS):
    """Returns (spec file, swagger doc, method, path, operation) of the operation ID, or None."""
    for f in sorted(spec_dir.rglob("*.json")):
        try:
            doc = json.loads(f.read_text(encoding="utf-8"))
        except (json.JSONDecodeError, UnicodeDecodeError):
            continue
        for path, ops in (doc.get("paths") or {}).items():
            for method, op in ops.items():
                if isinstance(op, dict) and op.get("operationId") == op_id:
                    return f, doc, method.upper(), path, op
    return None


def resolve(schema: dict, doc: dict) -> dict:
    """Follows $ref and merges allOf (properties of every part)."""
    seen = set()
    while "$ref" in schema and schema["$ref"] not in seen:
        seen.add(schema["$ref"])
        schema = doc.get("definitions", {}).get(schema["$ref"].split("/")[-1], {})
    if "allOf" in schema:
        merged = {"type": "object", "properties": {}}
        for part in schema["allOf"]:
            p = resolve(part, doc)
            merged["properties"].update(p.get("properties", {}))
        return merged
    return schema


def spec_tree(schema: dict, doc: dict, depth: int = 0, seen: frozenset = frozenset()):
    """The schema as nested dicts: {"t": object|array|string|number|integer|boolean, ...}."""
    ref = schema.get("$ref", "")
    s = resolve(schema, doc)
    t = s.get("type") or ("object" if "properties" in s else "any")
    node = {"t": t}
    for k in ("enum", "maxLength", "format"):
        if k in s:
            node[k] = s[k]
    if depth > 12 or (ref and ref in seen):
        return node
    seen = seen | {ref} if ref else seen
    if t == "array":
        node["items"] = spec_tree(s.get("items", {}), doc, depth + 1, seen)
    elif "properties" in s:
        node["props"] = {k: spec_tree(v, doc, depth + 1, seen) for k, v in s["properties"].items() if k not in ("links", "warnings")}
    return node


def body_schema(op: dict):
    for p in op.get("parameters", []):
        if p.get("in") == "body":
            return p.get("schema", {})
    return None


def render_tree(node, name="body", depth=0, max_depth=3, lines=None):
    lines = [] if lines is None else lines
    t = node["t"]
    extra = []
    if "enum" in node:
        e = node["enum"]
        extra.append("enum " + ", ".join(map(str, e[:6])) + (" ..." if len(e) > 6 else ""))
    if "maxLength" in node:
        extra.append(f"max {node['maxLength']}")
    shown = "array of " + node["items"]["t"] if t == "array" else t
    lines.append("  " * depth + f"{name}: {shown}" + (f"  ({'; '.join(extra)})" if extra else ""))
    child = node.get("props") or node.get("items", {}).get("props")
    if child and depth < max_depth:
        for k, v in child.items():
            render_tree(v, k + ("[]" if v["t"] == "array" else ""), depth + 1, max_depth, lines)
    elif child:
        lines.append("  " * (depth + 1) + f"... {len(child)} fields (--depth to see more)")
    return lines


# ---- samples ----

def norm_path(p: str) -> str:
    """A request path with every {{x}} / {x} segment as *, without host and query."""
    p = re.sub(r"^\{\{[^}]*\}\}", "", p.strip())  # {{HostName}}
    p = re.sub(r"^https?://[^/]+", "", p)
    p = p.split("?")[0].rstrip("/")
    return "/".join("*" if re.fullmatch(r"\{\{?[^}]*\}?\}", seg) else seg for seg in p.split("/"))


def oracle_samples(method: str, full_path: str, zips=None):
    """The Postman requests of the Oracle collections in the repo-root zip(s) with this method and
    path: [(collection, item path, parsed body or None)]."""
    want = norm_path(full_path)
    out = []
    for z in zips if zips is not None else sorted(ROOT.glob("hospitality-api-docs*.zip")):
        with zipfile.ZipFile(z) as zf:
            for name in zf.namelist():
                if not name.endswith(".postman_collection.json"):
                    continue
                try:
                    coll = json.loads(zf.read(name))
                except (json.JSONDecodeError, UnicodeDecodeError):
                    continue
                walk_items(coll.get("item", []), [], Path(name).name, method, want, out)
    return out


def walk_items(items, trail, coll, method, want, out):
    for it in items:
        if "item" in it:
            walk_items(it["item"], trail + [it.get("name", "")], coll, method, want, out)
            continue
        req = it.get("request") or {}
        url = req.get("url", "")
        raw = url.get("raw", "") if isinstance(url, dict) else url
        if req.get("method", "").upper() == method and norm_path(raw) == want:
            body = (req.get("body") or {}).get("raw")
            out.append((coll, " / ".join(trail + [it.get("name", "")]), lenient_json(body) if body else None))


def templates(op_id: str, tdir: Path = TEMPLATES):
    out = []
    for f in sorted(tdir.glob(op_id + ".json*")):
        text = f.read_text(encoding="utf-8")
        header = []  # the comment lines at the top of the file (source, verification), not later ones
        for ln in text.splitlines():
            if not ln.strip().startswith("//"):
                break
            header.append(ln.strip()[2:].strip())
        out.append((f, lenient_json(text), header[:4]))
    return out


# ---- comparisons ----

def kind(v) -> str:
    if is_placeholder(v):
        return "placeholder"
    if isinstance(v, bool):
        return "boolean"
    if isinstance(v, (int, float)):
        return "number"
    if isinstance(v, str):
        return "string"
    if isinstance(v, list):
        return "array"
    if isinstance(v, dict):
        return "object"
    return "null"


def spec_kind(t: str) -> str:
    return "number" if t in ("integer", "number") else t


def against_spec(node, value, path="body"):
    """Where a sample value differs from the spec: [(path, problem)]."""
    out = []
    k = kind(value)
    if node is None:
        return [(path, "not in the spec")]
    t = spec_kind(node["t"])
    if k == "placeholder" or t == "any":
        return out
    if t == "array" and k == "object":
        out.append((path, "spec: array, sample: ONE object"))
        node = node.get("items", {"t": "any"})
        t = spec_kind(node["t"])
    elif t == "object" and k == "array":
        return [(path, "spec: object, sample: array")]
    elif k in ("number", "string", "boolean") and t in ("number", "string", "boolean") and k != t:
        return [(path, f"spec: {t}, sample: {k}")]
    if k == "object" and "props" in node:
        for key, v in value.items():
            out += against_spec(node["props"].get(key), v, f"{path}.{key}")
    elif k == "array" and "items" in node:
        for v in value[:1]:
            out += against_spec(node["items"], v, path + "[]")
    return out


def leaf_paths(value, path="body"):
    """Every field path of a body (arrays as [])."""
    out = {path}
    if isinstance(value, dict):
        for k, v in value.items():
            out |= leaf_paths(v, f"{path}.{k}")
    elif isinstance(value, list):
        for v in value[:1]:
            out |= leaf_paths(v, path + "[]")
    return out


def compare_bodies(ref, built, path="body"):
    """Structure differences of a built body against a reference body: [(path, problem)]."""
    kr, kb = kind(ref), kind(built)
    if kr == "placeholder" or kb == "placeholder":
        return []
    if kr != kb:
        if {kr, kb} <= {"number", "string"}:
            return []  # OPERA accepts both for numbers and codes; the shape is what matters
        return [(path, f"reference: {kr}, built: {kb}")]
    out = []
    if kr == "object":
        for k in ref:
            if k not in built:
                out.append((f"{path}.{k}", "missing in the built body"))
            else:
                out += compare_bodies(ref[k], built[k], f"{path}.{k}")
        for k in built:
            if k not in ref:
                out.append((f"{path}.{k}", "not in the reference (check it is needed)"))
    elif kr == "array" and ref and built:
        out += compare_bodies(ref[0], built[0], path + "[]")
    return out


def quirks(op_id: str, docs=QUIRK_DOCS, limit=8):
    out = []
    pat = re.compile(r"\b" + re.escape(op_id) + r"\b")
    for d in docs:
        if not d.exists():
            continue
        for n, line in enumerate(d.read_text(encoding="utf-8").splitlines(), 1):
            if pat.search(line):
                out.append(f"{d.name}:{n}: " + re.sub(r"\s+", " ", line.strip())[:240])
    return out[:limit]


# ---- the card ----

def card(op_id: str, depth: int = 3, spec_dir: Path = SPECS, zips=None, tdir: Path = TEMPLATES, docs=QUIRK_DOCS) -> dict:
    found = find_operation(op_id, spec_dir)
    if not found:
        raise SystemExit(f"operation {op_id!r} not found in {spec_dir}")
    f, doc, method, path, op = found
    full = (doc.get("basePath") or "") + path
    bs = body_schema(op)
    tree = spec_tree(bs, doc) if bs else None
    tpl = templates(op_id, tdir)
    smp = oracle_samples(method, full, zips)
    diffs, always = [], None
    for src, body in [(str(t[0].name), t[1]) for t in tpl] + [(s[1], s[2]) for s in smp]:
        if body is None or tree is None:
            continue
        for p, problem in against_spec(tree, body):
            diffs.append({"source": src, "path": p, "problem": problem})
        paths = leaf_paths(body)
        always = paths if always is None else always & paths
    status = "verified (template)" if tpl else ("Oracle sample" if smp else "spec only, UNVERIFIED: ask for a working request")
    return {
        "operation": op_id, "spec": str(f.relative_to(ROOT)) if f.is_relative_to(ROOT) else str(f), "method": method, "path": full,
        "parameters": [f"{p.get('name')} ({p.get('in')}{', required' if p.get('required') else ''})" for p in op.get("parameters", [])
                       if p.get("name") and p.get("in") in ("path", "query")],
        "body": render_tree(tree, max_depth=depth) if tree else [],
        "templates": [{"file": t[0].name, "notes": t[2], "body": t[1]} for t in tpl],
        "samples": [{"collection": s[0], "request": s[1], "body": s[2]} for s in smp],
        "differences": diffs,
        "alwaysSent": sorted(p for p in (always or set()) if p != "body"),
        "quirks": quirks(op_id, docs),
        "status": status,
        "_tree": tree,
    }


def print_card(c: dict) -> None:
    print(f"== {c['operation']}  {c['method']} {c['path']}  ({c['spec']})")
    print(f"STATUS: {c['status']}")
    if c["parameters"]:
        print("parameters: " + ", ".join(c["parameters"]))
    print("\n-- spec body (the spec is NOT proof of shape)")
    print("\n".join(c["body"]) or "  (no body)")
    print("\n-- hotel templates (docs/ohip-templates)")
    for t in c["templates"]:
        print(f"  {t['file']}: " + " | ".join(t["notes"]))
    if not c["templates"]:
        print("  none")
    print(f"\n-- Oracle samples (Postman collections): {len(c['samples'])}")
    for s in c["samples"][:10]:
        print(f"  {s['request']}  [{s['collection']}]" + ("" if s["body"] is not None else "  (no JSON body)"))
    print("\n-- samples vs spec")
    seen = set()
    for d in c["differences"]:
        key = (d["path"], d["problem"])
        if key not in seen:
            seen.add(key)
            print(f"  ! {d['path']}: {d['problem']}   ({d['source']})")
    if not seen:
        print("  no difference found" if c["templates"] or c["samples"] else "  nothing to compare: no template or sample")
    if c["alwaysSent"]:
        print("\n-- sent by every template/sample (treat as required): " + ", ".join(c["alwaysSent"]))
    print("\n-- known quirks (docs)")
    print("\n".join("  " + q for q in c["quirks"]) or "  none recorded")
    if not c["templates"]:
        print("\nNEXT: ask the user for a working request; until then build from the Oracle sample (or the spec),"
              " probe on UAT with ONE small posting, change ONE thing per attempt, stop after two HTTP 500s.")


def main(argv=None) -> int:
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("operation", help="OHIP operation ID, e.g. postBillingCharges")
    ap.add_argument("--compare", type=Path, help="a body the tool built (dry-run request file or plain body)")
    ap.add_argument("--depth", type=int, default=3, help="depth of the spec body tree (default 3)")
    ap.add_argument("--json", action="store_true", help="print the card as JSON")
    a = ap.parse_args(argv)
    # A Windows console (cp1252) cannot print every character of the docs: replace, never crash.
    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(errors="replace")
    c = card(a.operation, a.depth)
    if a.json:
        print(json.dumps({k: v for k, v in c.items() if not k.startswith("_")}, indent=2, sort_keys=True, default=str))
    else:
        print_card(c)
    if not a.compare:
        return 0
    built = json.loads(a.compare.read_text(encoding="utf-8"))
    if isinstance(built, dict) and "body" in built and "operation" in built:
        built = built["body"]
    ref_src, ref = next(((t["file"], t["body"]) for t in c["templates"] if t["body"] is not None),
                        next(((s["request"], s["body"]) for s in c["samples"] if s["body"] is not None), (None, None)))
    print(f"\n-- compare {a.compare.name} with {ref_src or 'nothing (no template or sample)'}")
    if ref is None:
        return 1
    diffs = compare_bodies(ref, built)
    for p, problem in diffs:
        print(f"  ! {p}: {problem}")
    print("  same structure" if not diffs else f"  {len(diffs)} difference(s)")
    return 1 if diffs else 0


if __name__ == "__main__":
    sys.exit(main())
