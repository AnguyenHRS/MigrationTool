"""PreToolUse hook (Bash, PowerShell): Claude Code never writes to or tests in Production
(CLAUDE.md rule 10) and test-posts only to HRSSG-UAT (CLAUDE.md rule 11).

Denies a command that
  - mentions ALLOW_PRODUCTION (any case), or
  - names a production hotel folder (hotels/<name> whose hotel.json has "production": true, or
    whose name ends in -PRD / -PROD, even without a readable hotel.json: fail closed) and
    writes to OHIP, or is neither local work nor a read-only oxi2ohip command (see
    local_problem), or
  - writes to OHIP (a `post` without --dry-run, `resolve apply`, a curl that sends data or a
    non-GET method, a Postman run) and names a hotel folder other than HRSSG-UAT, or
  - sends an HTTP write (curl, Invoke-WebRequest/RestMethod) to a host that is neither UAT
    (*.oc-test.com) nor this PC.

Production folder (user, 2026-11-29 and 2026-11-30, decisions.md): file commands (list, copy,
compare, search) and the oxi2ohip commands that read OPERA Cloud with GETs only (the read-only
transport ohip.ReadOnly, which lets through GET, HEAD and the token request) or never call it;
see PROD_READ. Every post, apply and test, and any program the hook cannot see into (python,
node, scripts, executables, other `go run`, `go test`), is denied: fail closed.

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

# Anything that can reach the network, wherever it appears in the command.
NETWORK = re.compile(
    r"\b(curl|wget|invoke-webrequest|invoke-restmethod|iwr|irm|postman|newman|wails|"
    r"start-bitstransfer|net\.webclient|system\.net|httpclient)\b",
    re.IGNORECASE,
)
# Commands that only read or move local files. awk, xargs and find -exec are left out: they
# can start any program. Pipeline cmdlets may run a script block, but its contents are checked
# as their own piece (the split below breaks at braces).
LOCAL = {
    "cd", "pwd", "ls", "dir", "cp", "copy", "mv", "move", "mkdir", "rm", "rmdir", "del", "touch",
    "find", "grep", "rg", "wc", "head", "tail", "cat", "type", "sed", "diff", "cmp", "comm",
    "sort", "uniq", "cut", "tr", "echo", "printf", "test", "du", "df", "stat", "file", "tee",
    "basename", "dirname", "realpath", "md5sum", "sha1sum", "sha256sum", "jq", "xmllint",
    "tar", "zip", "unzip", "robocopy", "xcopy", "true", "false",
    "get-childitem", "gci", "get-content", "gc", "get-item", "gi", "test-path", "resolve-path",
    "copy-item", "move-item", "new-item", "remove-item", "rename-item", "set-location", "sl",
    "get-location", "select-string", "sls", "measure-object", "compare-object", "get-filehash",
    "select-object", "where-object", "foreach-object", "sort-object", "group-object",
    "format-table", "format-list", "out-string", "out-file", "write-output", "write-host",
    "expand-archive", "compress-archive", "convertfrom-json", "convertto-json",
}
# oxi2ohip commands Claude may run on a production folder (user, 2026-11-30): each one never
# calls OHIP or reads it with GETs only, through the read-only transport (ohip.ReadOnly: GET,
# HEAD and the token request; anything else is refused inside the client), so nothing is
# written to the production cloud. Not listed, so denied: post, utility post and update post
# without --dry-run, resolve apply, license install, store, mcp, and any command added later.
# Each entry: (command words, flag that must be present or None).
PROD_READ = [
    (("version",), None), (("license", "machine"), None), (("license", "status"), None),
    (("ping",), None), (("transform",), None),
    (("mapping", "check"), None), (("mapping", "codes"), None),
    (("catalogue", "snapshot"), None), (("catalogue", "from-mapping"), None),
    (("validate",), None), (("post",), "--dry-run"),
    (("rate", "show"), None), (("package", "show"), None), (("restriction", "show"), None),
    (("ar", "accounts"), None),
    (("utility", "check"), None), (("utility", "compare"), None),
    (("utility", "post"), "--dry-run"),
    (("update", "list"), None), (("update", "template"), None), (("update", "check"), None),
    (("update", "post"), "--dry-run"),
    (("monitor",), None), (("probe",), None), (("settings", "check"), None),
    (("resolve", "check"), None), (("resolve", "template"), None),
    (("report",), None), (("audit",), None), (("emails", "check"), None),
]
GLOBAL_BOOL = {"--verbose", "-verbose"}
OXI_PATH = re.compile(r"^(\.[\\/])?(cmd[\\/])?oxi2ohip(\.exe)?$", re.IGNORECASE)
SPLIT = re.compile(r"&&|\|\||[;|&\n(){}`]|\$\(")
TOKEN = re.compile(r'"[^"]*"|\'[^\']*\'|\S+')
ENV_ARG = re.compile(r"--env(=|\s+)(\"[^\"]*\"|'[^']*'|\S+)", re.IGNORECASE)


def is_production(name: str) -> bool:
    if PROD_NAME.search(name):
        return True
    try:
        with open(os.path.join(ROOT, "hotels", name, "hotel.json"), encoding="utf-8-sig") as f:
            return json.load(f).get("production") is True
    except (OSError, ValueError, AttributeError):
        return False  # not a hotel folder (or app.json): nothing known to be production


def is_write(command: str) -> bool:
    # Checked per simple command, so a --dry-run in one does not cover a live post in the next.
    # curl and Postman always count; a CLI post only without --dry-run.
    for piece in re.split(r"&&|\|\||[;&\n]", command):
        if re.search(r"\bcurl\b|\bpostman\b", piece, re.IGNORECASE) and WRITE.search(piece):
            return True
        if WRITE.search(piece) and not DRY_RUN.search(piece):
            return True
    return False


# An HTTP write from the shell: curl with a body or a non-GET method, or a PowerShell web
# cmdlet with -Body or a non-GET -Method.
HTTP_WRITE = re.compile(
    r"\bcurl\b.*(\s-X\s*(POST|PUT|PATCH|DELETE)\b|\s--request\s+(POST|PUT|PATCH|DELETE)\b"
    r"|\s(-d|--data\S*|-F|--form\S*|-T|--upload-file|--json)\s)"
    r"|\b(invoke-webrequest|invoke-restmethod|iwr|irm)\b.*\s-(method\s+(post|put|patch|delete|merge)\b|body\b)",
    re.IGNORECASE,
)
URL_HOST = re.compile(r"https?://([^/\s\"':?#]+)", re.IGNORECASE)


def non_uat_write_host(command: str):
    """The first host of an HTTP write that is neither UAT nor this PC, or None (rule 10)."""
    if not HTTP_WRITE.search(command):
        return None
    for host in URL_HOST.findall(command):
        h = host.lower()
        if not (h.endswith(".oc-test.com") or h in ("localhost", "127.0.0.1")):
            return host
    return None


def unquote(tok: str) -> str:
    return tok[1:-1] if len(tok) >= 2 and tok[0] == tok[-1] and tok[0] in "\"'" else tok


def oxi_problem(args):
    """Why an oxi2ohip call (its arguments after the program) is not read-only, or None."""
    i = 0
    while i < len(args) and args[i].startswith("-"):
        i += 1 if ("=" in args[i] or args[i].lower() in GLOBAL_BOOL) else 2
    words = [a.lower() for a in args[i:]]
    rest = [a.lower() for a in args]
    for cmd, flag in PROD_READ:
        if tuple(words[:len(cmd)]) == cmd and (flag is None or flag in rest):
            return None
    name = " ".join(words[:2]) or "(no command)"
    return f"it runs oxi2ohip {name}, which is not one of the read-only commands"


def piece_problem(piece: str):
    """Why one simple command is not local work, or None."""
    toks = [t for t in TOKEN.findall(piece) if t not in (">", ">>", "<", "2>", "2>&1")]
    # Bash VAR=value prefixes; PowerShell `$x = <command>` assignments: check the command.
    while toks and re.match(r"^[A-Za-z_]\w*=", toks[0]):
        toks = toks[1:]
    if len(toks) >= 2 and re.match(r"^\$\w+$", toks[0]) and toks[1] == "=":
        toks = toks[2:]
    if not toks:
        return None
    first = unquote(toks[0])
    low = first.lower()
    if low == "go":
        if len(toks) >= 3 and toks[1].lower() == "run" and OXI_PATH.match(unquote(toks[2])):
            return oxi_problem([unquote(t) for t in toks[3:]])
        return "it runs go other than `go run ./cmd/oxi2ohip`"
    if OXI_PATH.match(first) or re.search(r"[\\/]oxi2ohip(\.exe)?$", first, re.IGNORECASE):
        return oxi_problem([unquote(t) for t in toks[1:]])
    if low in LOCAL:
        if low == "find" and re.search(r"\s-(exec|execdir|ok|okdir|delete)\b", piece):
            return "it runs find with -exec or -delete"
        return None
    if re.match(r"^[.$@\-0-9]", first) and not re.search(r"[\\/]", first):
        # Property access, a number, a flag or a variable in a split-off piece: no program.
        return None if not first.startswith("$") else "it calls a program through a variable"
    return f"it runs `{first}`, which the hook cannot check for OHIP calls"


def local_problem(command: str):
    """Why a command naming a production folder is not local or read-only work, or None."""
    m = NETWORK.search(command)
    if m:
        return f"it can reach the network ({m.group(0)}) outside oxi2ohip's read-only client"
    # rule 3 and 10: never read or change an .env; the only use allowed is --env <file>.
    if re.search(r"\.env\b", ENV_ARG.sub(" ", command), re.IGNORECASE):
        return "it touches an .env file other than as --env of an oxi2ohip command"
    for piece in SPLIT.split(command):
        why = piece_problem(piece.strip())
        if why:
            return why
    return None


def reason(command: str):
    if "allow_production" in command.lower():
        return "Blocked by CLAUDE.md rule 10 (Claude Code never sends a request to Production): the command mentions ALLOW_PRODUCTION"
    host = non_uat_write_host(command)
    if host:
        return ("Blocked by CLAUDE.md rule 10 (Claude Code never writes to Production): the command "
                f"sends an HTTP write to {host}, which is not a UAT host (*.oc-test.com)")
    names = sorted(set(HOTEL.findall(command)))
    for name in names:
        if is_production(name):
            if is_write(command):
                return ("Blocked by CLAUDE.md rule 10 (Claude Code never posts or tests in Production): "
                        f"the command writes to OHIP with hotel folder hotels/{name}, which is production")
            why = local_problem(command)
            if why:
                return ("Blocked by CLAUDE.md rule 10 (Claude Code never posts or tests in Production): "
                        f"the command uses hotel folder hotels/{name}, which is production, and {why}. "
                        "Only file commands and the read-only oxi2ohip commands (validate, mapping check, "
                        "catalogue snapshot, settings check, ping, post --dry-run, the show, check and "
                        "monitor commands) may name a production folder")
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
