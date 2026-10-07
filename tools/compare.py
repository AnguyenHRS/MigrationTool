#!/usr/bin/env python3
"""Run `transform` from each implementation on every sample and compare the JSON.

Prints a table per sample: Go vs expected, Python vs expected, Go vs Python.
Implementations that are not built yet are skipped. Exit code 1 if any mismatch.

Usage (from the repository root):  python tools/compare.py [--only go|python] [--kind profile|reservation]
"""
from __future__ import annotations

import argparse
import json
import shutil
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
IMPLS = {
    "go": (["go", "run", "./cmd/oxi2ohip"], ROOT / "go"),
    "python": (["uv", "run", "oxi2ohip"], ROOT / "python"),
}


def available(name: str) -> bool:
    cmd, cwd = IMPLS[name]
    if shutil.which(cmd[0]) is None:
        return False
    marker = cwd / ("go.mod" if name == "go" else "pyproject.toml")
    entry = cwd / "cmd" / "oxi2ohip" if name == "go" else cwd / "src"
    return marker.exists() and entry.exists()


def run(name: str, kind: str, sample: Path):
    cmd, cwd = IMPLS[name]
    proc = subprocess.run(cmd + ["--mapping", str(ROOT / "mapping"), "transform", kind, str(sample)],
                          cwd=cwd, capture_output=True, text=True, encoding="utf-8")
    if proc.returncode != 0:
        return None, proc.stderr.strip().splitlines()[-1:] or ["failed"]
    try:
        return json.loads(proc.stdout), None
    except json.JSONDecodeError as e:
        return None, [f"invalid JSON: {e}"]


def diff(a, b, path: str = "$", out: list[str] | None = None, limit: int = 8) -> list[str]:
    out = [] if out is None else out
    if len(out) >= limit:
        return out
    if type(a) is not type(b):
        out.append(f"{path}: {type(a).__name__} vs {type(b).__name__}")
    elif isinstance(a, dict):
        for k in sorted(set(a) | set(b)):
            if k not in a or k not in b:
                out.append(f"{path}.{k}: {'missing left' if k not in a else 'missing right'}")
            else:
                diff(a[k], b[k], f"{path}.{k}", out, limit)
    elif isinstance(a, list):
        if len(a) != len(b):
            out.append(f"{path}: {len(a)} items vs {len(b)}")
        for i, (x, y) in enumerate(zip(a, b)):
            diff(x, y, f"{path}[{i}]", out, limit)
    elif a != b:
        out.append(f"{path}: {a!r} vs {b!r}")
    return out


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--only", choices=list(IMPLS))
    ap.add_argument("--kind", choices=["profile", "reservation"])
    args = ap.parse_args()

    impls = [n for n in IMPLS if (args.only in (None, n)) and available(n)]
    if not impls:
        print("No implementation is ready yet (need go/cmd/oxi2ohip or python/src).")
        return 1
    print("Implementations:", ", ".join(impls))

    bad = 0
    for kind in ["profile", "reservation"]:
        if args.kind and args.kind != kind:
            continue
        for sample in sorted((ROOT / "testdata" / "samples" / kind).glob("*.xml")):
            exp_path = ROOT / "testdata" / "expected" / kind / f"{sample.stem}.json"
            expected = json.loads(exp_path.read_text(encoding="utf-8")) if exp_path.exists() else None
            results = {n: run(n, kind, sample) for n in impls}
            line = [f"{kind}/{sample.stem}"]
            details: list[str] = []
            for n, (out, err) in results.items():
                if err:
                    line.append(f"{n}: ERROR"); details += [f"  {n}: {e}" for e in err]; bad += 1
                elif expected is None:
                    line.append(f"{n}: (no expected)")
                else:
                    d = diff(out, expected)
                    line.append(f"{n} vs expected: {'OK' if not d else f'{len(d)} diffs'}")
                    details += [f"  {n}: {x}" for x in d]; bad += bool(d)
            if len(impls) == 2 and all(r[0] is not None for r in results.values()):
                d = diff(results["go"][0], results["python"][0])
                line.append(f"go vs python: {'OK' if not d else f'{len(d)} diffs'}")
                details += [f"  go/python: {x}" for x in d]; bad += bool(d)
            print(" | ".join(line))
            for x in details:
                print(x)
    print("\nRESULT:", "all match" if not bad else f"{bad} problem(s)")
    return 0 if not bad else 1


if __name__ == "__main__":
    sys.exit(main())
