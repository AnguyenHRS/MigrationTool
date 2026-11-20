"""PreToolUse hook (Bash): Claude Code never sends a request to Production (CLAUDE.md rule 10)
and test-posts only to HRSSG-UAT (CLAUDE.md rule 11).

Denies a Bash command that
  - mentions ALLOW_PRODUCTION (any case), or
  - names a hotel folder (hotels/<name>) whose hotel.json has "production": true, or whose
    name ends in -PRD / -PROD (refused even without a readable hotel.json: fail closed), or
  - writes to OHIP (a `post` without --dry-run, `resolve apply`, a curl that sends data or a
    non-GET method, a Postman run) and names a hotel folder other than HRSSG-UAT.

Reads the hook payload on stdin; prints a deny decision as JSON, or nothing to let it pass.
It never reads an .env file.
"""

import json
import os
import re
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


def reason(command: str):
    if "allow_production" in command.lower():
        return "Blocked by CLAUDE.md rule 10 (Claude Code never sends a request to Production): the command mentions ALLOW_PRODUCTION"
    names = sorted(set(HOTEL.findall(command)))
    for name in names:
        if is_production(name):
            return ("Blocked by CLAUDE.md rule 10 (Claude Code never sends a request to Production): "
                    f"the command uses hotel folder hotels/{name}, which is production")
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
            "permissionDecisionReason": why + ". Those runs are done by the user, outside Claude Code.",
        }}))


if __name__ == "__main__":
    main()
