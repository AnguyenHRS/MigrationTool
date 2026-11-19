"""PreToolUse hook (Bash): Claude Code never sends a request to Production (CLAUDE.md rule 10).

Denies a Bash command that
  - mentions ALLOW_PRODUCTION (any case), or
  - names a hotel folder (hotels/<name>) whose hotel.json has "production": true, or whose
    name ends in -PRD / -PROD (refused even without a readable hotel.json: fail closed).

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


def is_production(name: str) -> bool:
    if PROD_NAME.search(name):
        return True
    try:
        with open(os.path.join(ROOT, "hotels", name, "hotel.json"), encoding="utf-8-sig") as f:
            return json.load(f).get("production") is True
    except (OSError, ValueError, AttributeError):
        return False  # not a hotel folder (or app.json): nothing known to be production


def reason(command: str):
    if "allow_production" in command.lower():
        return "the command mentions ALLOW_PRODUCTION"
    for name in sorted(set(HOTEL.findall(command))):
        if is_production(name):
            return f"the command uses hotel folder hotels/{name}, which is production"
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
            "permissionDecisionReason": "Blocked by CLAUDE.md rule 10 (Claude Code never sends a request to Production): "
            + why + ". Production runs are done by the user, outside Claude Code.",
        }}))


if __name__ == "__main__":
    main()
