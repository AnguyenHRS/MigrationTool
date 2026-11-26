"""PreToolUse hook (Bash, PowerShell): Claude Code reads from Production but never writes to it
(CLAUDE.md rule 10, user 2026-11-26) and test-posts only to HRSSG-UAT (CLAUDE.md rule 11).

A command that names a production hotel folder (hotels/<name> whose hotel.json has
"production": true, or whose name ends in -PRD / -PROD, refused even without a readable
hotel.json: fail closed) passes only when it can only read:
  - no ALLOW_PRODUCTION, no curl / wget / Invoke-WebRequest / Invoke-RestMethod / Postman;
  - every oxi2ohip call in it is a read-only command (READ_ONLY below); a `post` only with
    --dry-run; never a store flag (--adopt-store, --new-store, --restore-store);
  - an oxi2ohip call that cannot be parsed is denied.
Plain local reads (ls, grep, cat, ...) of a production folder pass: they send nothing.

Any command that writes to OHIP (a `post` without --dry-run, `resolve apply`, a curl that sends
data or a non-GET method, a Postman run) and names a hotel folder other than HRSSG-UAT is
denied (rule 11).

Reads the hook payload on stdin; prints a deny decision as JSON, or nothing to let it pass.
It never reads an .env file.
"""

import json
import os
import re
import shlex
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
HOTEL = re.compile(r"hotels[\\/]+([A-Za-z0-9_.-]+)", re.IGNORECASE)
PROD_NAME = re.compile(r"-(PRD|PROD)$", re.IGNORECASE)
TEST_HOTEL = "HRSSG-UAT"  # rule 11: the only hotel Claude writes to
# A write to OHIP: the CLI's post commands (post, utility post, update post), resolve apply,
# curl with a body or a non-GET method, a Postman collection run. A dry run sends no write.
WRITE = re.compile(
    r"\bpost\b|\bresolve\s+apply\b|\bpostman\b"
    r"|\bcurl\b.*(\s-X\s*(POST|PUT|PATCH|DELETE)\b|\s--request\s+(POST|PUT|PATCH|DELETE)\b|\s(-d|--data\S*|-F|--form\S*)\s)",
    re.IGNORECASE,
)
DRY_RUN = re.compile(r"--dry-run\b", re.IGNORECASE)
# Rule 10: HTTP clients other than the CLI never touch a production folder.
HTTP_CLIENT = re.compile(r"\b(curl|wget|postman|newman|invoke-webrequest|invoke-restmethod|iwr|irm)\b", re.IGNORECASE)

# Rule 10: the oxi2ohip commands allowed with a production folder (docs/cli-contract.md: GET and
# the token request only, or local reads). `post` only with --dry-run (checked apart).
READ_ONLY = {
    ("version",), ("license", "status"), ("license", "machine"), ("ping",), ("transform",),
    ("mapping", "check"), ("mapping", "codes"), ("catalogue", "snapshot"), ("catalogue", "from-mapping"),
    ("validate",), ("post",), ("rate", "show"), ("package", "show"), ("package", "show-group"),
    ("restriction", "show"), ("ar", "accounts"), ("settings", "check"), ("utility", "check"),
    ("utility", "compare"), ("update", "list"), ("report",), ("audit",), ("resolve", "check"),
    ("resolve", "template"),
}
STORE_FLAGS = {"--adopt-store", "--new-store", "--restore-store"}
# Global flags that take a value (docs/cli-contract.md "Global flags").
VALUE_FLAGS = {"--env", "--mapping", "--store", "--settings", "--tokens", "--catalogue"}
CLI = re.compile(r"(^|[\\/])oxi2ohip(-ui)?(\.exe)?$", re.IGNORECASE)
SEGMENT = re.compile(r"&&|\|\||[;|\n]")


class Unparsed(Exception):
    pass


def is_production(name: str) -> bool:
    if PROD_NAME.search(name):
        return True
    try:
        with open(os.path.join(ROOT, "hotels", name, "hotel.json"), encoding="utf-8-sig") as f:
            return json.load(f).get("production") is True
    except (OSError, ValueError, AttributeError):
        return False  # not a hotel folder (or app.json): nothing known to be production


def is_write(command: str) -> bool:
    # curl and Postman always count; a CLI post only without --dry-run.
    if re.search(r"\bcurl\b|\bpostman\b", command, re.IGNORECASE) and WRITE.search(command):
        return True
    return bool(WRITE.search(command)) and not DRY_RUN.search(command)


def cli_calls(command: str):
    """Yields (command words, args) for each oxi2ohip call; raises Unparsed when a segment that
    mentions oxi2ohip cannot be split or read."""
    for seg in SEGMENT.split(command):
        if "oxi2ohip" not in seg.lower():
            continue
        try:
            # Not POSIX rules: Windows paths keep their backslashes; quotes are stripped after.
            words = [w.strip("\"'") for w in shlex.split(seg, posix=False)]
        except ValueError as e:
            raise Unparsed(str(e))
        if any(w.startswith("$") or "%" in w for w in words):
            raise Unparsed("a shell variable in the call hides its flags")
        start = None
        for i, w in enumerate(words):
            if CLI.search(w):
                start = i + 1
                break
            if w == "run" and i + 1 < len(words) and words[i + 1].rstrip("/\\").lower().endswith("cmd/oxi2ohip"):
                start = i + 2
                break
        if start is None:
            raise Unparsed("oxi2ohip named but not called plainly")
        args, sub, i = words[start:], [], 0
        while i < len(args):
            a = args[i]
            if a.startswith("--") and not sub:
                if "=" not in a and a in VALUE_FLAGS:
                    i += 1
            elif not a.startswith("-") and len(sub) < 2:
                sub.append(a.lower())
            i += 1
        if not sub:
            raise Unparsed("no command after oxi2ohip")
        yield tuple(sub), args


def production_read_only(command: str):
    """None when the command only reads; else why it is not allowed with a production folder."""
    if HTTP_CLIENT.search(command):
        return "an HTTP client (curl, wget, Postman, Invoke-WebRequest) is never used with a production folder"
    try:
        for sub, args in cli_calls(command):
            if not (sub[:1] in READ_ONLY or sub[:2] in READ_ONLY):
                return f"oxi2ohip {' '.join(sub)} is not a read-only command"
            if sub[0] == "post" and "--dry-run" not in args:
                return "a live post is never run with a production folder (only post --dry-run)"
            if sub[0] in ("utility", "update") and "post" in sub:
                return "a utility or update post is never run with a production folder"
            if STORE_FLAGS & {a.split("=")[0] for a in args}:
                return "the store flags change the job store's hotel and are for a live post only"
    except Unparsed as e:
        return f"the oxi2ohip call could not be checked ({e}): denied to be safe"
    return None


def reason(command: str):
    if "allow_production" in command.lower():
        return "Blocked by CLAUDE.md rule 10 (Claude Code never writes to Production): the command mentions ALLOW_PRODUCTION"
    names = sorted(set(HOTEL.findall(command)))
    for name in names:
        if is_production(name):
            why = production_read_only(command)
            if why:
                return ("Blocked by CLAUDE.md rule 10 (Claude Code reads from Production but never writes to it): "
                        f"the command uses hotel folder hotels/{name}, which is production, and {why}")
    others = [n for n in names if n.upper() != TEST_HOTEL]
    if others and is_write(command):
        return ("Blocked by CLAUDE.md rule 11 (Claude Code test-posts only to HRSSG-UAT): the command "
                f"writes to OHIP with hotel folder hotels/{others[0]}. Use a copy under hotels/HRSSG-UAT, "
                "or let the user post to this hotel")
    return None


def main() -> None:
    try:
        payload = json.load(sys.stdin)
    except ValueError:
        return
    command = (payload.get("tool_input") or {}).get("command") or ""
    why = reason(command)
    if why:
        print(json.dumps({"hookSpecificOutput": {
            "hookEventName": "PreToolUse",
            "permissionDecision": "deny",
            "permissionDecisionReason": why + ". Writes to production are done by the user, outside Claude Code.",
        }}))


if __name__ == "__main__":
    main()
