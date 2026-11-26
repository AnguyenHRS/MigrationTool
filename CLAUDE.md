# oxi2ohip — OPERA V5 (OXI XML) → OPERA Cloud (OHIP) migration tool

Clean-room rebuild of the HRS PMS Migration Tool. It reads OPERA V5 OXI XML exports
(profiles, reservations), maps V5 codes to OPERA Cloud codes, and posts them through
OHIP REST APIs, keeping all state in a local SQLite job store.

## Read before working
- docs/reverse-engineering-report.md — how the original tool works, field mappings,
  API sequence, and the bugs we must NOT repeat (section "Error and troubleshooting analysis").
- docs/build-plan.md — the phases, their acceptance criteria, and what is in scope now.
- docs/cli-contract.md — the CLI every implementation must expose.
- docs/ohip-operations.md — the only OHIP operations we call.
- docs/decisions.md — decisions already taken; add new ones there.

## Repository layout
- go/        Go implementation (primary). Has its own CLAUDE.md.
- python/    Optional second implementation. Has its own CLAUDE.md.
- mapping/   The 44 code-mapping JSON files (copied from the original tool). Shared.
- testdata/  Masked OXI samples, legacy outputs and curated expected JSON. Shared.
- tools/     Helper scripts (golden export, cross-implementation compare). Shared.

## Hard rules (apply to every implementation)
1. Never send an empty string or null for a code field. Unmapped code = validation
   error reported before posting, never a silent "".
2. Mask card numbers at load: keep the last 4 digits only. Never write a full PAN to
   disk, logs, SQLite or test files. Never log request bodies that contain card data.
   Cards are posted as tokens from the provider token file (`--tokens`); never log or
   commit tokens or the token file. Exception (decisions.md 2026-10-31): with the setting
   `postCardNumbers` on (switched on in the Connection screen with the day code), a card
   without a token is sent with its number from the export, which exists only in memory and
   only inside the live HTTP request (bodies and files hold the `{{card:...}}` placeholder).
   On a UAT host the tool always sends the industry test number of the card type, never a
   guest's card. A masked or partial export value (no full number) is sent as is, UAT
   included (decisions.md 2026-11-21). Tests use industry test numbers only.
3. Secrets come from `.env` only (see `.env.example`). Never print config with secrets.
   Never read `.env` yourself; ask the user if a value is needed.
4. Mapping files keep the original format:
   `{ "defaultValue": "...", "migrateAsIs": false, "collection": { "<cloudCode>": ["<v5Code>", ...] } }`
   Resolution order: explicit mapping → same code if it exists in the cloud catalogue →
   defaultValue (only if enabled) → error. A V5 code under two cloud keys is an error.
5. Transformers are pure functions (XML struct in → OHIP JSON out). No HTTP inside them.
6. Every transformer change must pass the golden tests in testdata/.
7. Talk to UAT only (host ends in `oc-test.com`, see docs/decisions.md). Other hosts are
   refused unless `ALLOW_PRODUCTION=true` is set.
8. Shared folders (mapping/, testdata/, docs/, tools/) are read-only during an
   implementation phase. If one looks wrong, say so and stop; the user decides.
   Exceptions, each only after the user reviews the result: `/curate-expected` writes
   `testdata/expected/`; phase 3b writes the catalogue snapshot in `testdata/catalogue/`.
9. docs/decisions.md overrides docs/reverse-engineering-report.md where they differ.
10. **Claude Code reads from Production but never writes to it** (user, 2026-11-19; reads
    allowed 2026-11-26). This holds even when `ALLOW_PRODUCTION=true` and even when asked in the
    session: rule 7's switch is for the user running the tool, never for Claude. With a
    production `.env`, settings or hotel folder (`hotel.json` `"production": true`, a name
    ending in -PRD/-PROD, a host not ending in `oc-test.com`, or not known to be UAT), Claude
    runs only read-only commands: local file reads and the CLI's `validate`, `post --dry-run`,
    `rate show`, `package show`/`show-group`, `restriction show`, `ar accounts`,
    `settings check`, `catalogue snapshot`, `ping`, `transform`, `mapping`, `report`, `audit`,
    `resolve check`/`template`, `utility check`/`compare`, `update list`, `license status`.
    Never a live `post`, `utility post`, `update post`, `resolve apply`, `license install`,
    `store import-legacy`/`export-legacy`, `mcp`, `monitor`, a store flag (`--adopt-store`,
    `--new-store`, `--restore-store`), curl, wget, Invoke-WebRequest or Postman. Claude never
    sets or passes `ALLOW_PRODUCTION` and never changes an `.env` host. When unsure whether a
    target is UAT, or whether a command only reads, stop and ask; writes to production are done
    by the user, outside Claude Code. Enforced by the PreToolUse hook
    `.claude/hooks/no-production.py` (`.claude/settings.json`): a Bash or PowerShell command that
    mentions `ALLOW_PRODUCTION`, or names a production hotel folder and is not one of the reads
    above (an oxi2ohip call it cannot parse, such as one with a shell variable, is denied), is
    denied. Never disable or work around the hook.
11. **Claude Code test-posts only to HRSSG-UAT** (user, 2026-11-19). Every command Claude runs
    that writes to OHIP (`post` without `--dry-run`, `utility post`, `update post`, `resolve apply`,
    check-in, any POST/PUT/PATCH/DELETE through curl or Postman) uses the hotel folder
    `hotels/HRSSG-UAT`, or a copy made from it (its samples, a `runs/uat-*` job store copy with
    HRSSG-UAT's `.env` and settings). Other UAT hotels (PDXSIN-UAT, AMAMNYC-UAT, …) get no writes
    from Claude, even when asked in the session; the user posts there. Read-only commands
    (`validate`, online or offline, `post --dry-run`, `catalogue snapshot`, `settings check`) on
    other UAT folders stay allowed. A test of another hotel's data is done by copying the record into
    `hotels/HRSSG-UAT/samples/` with HRSSG codes. Rule 10 still applies. Enforced by the same hook:
    a Bash command that writes and names a hotel folder other than HRSSG-UAT is denied. Never
    disable or work around it.

## Working style
- Plan first for anything larger than one file; wait for approval before coding.
- Work one phase of docs/build-plan.md at a time. A phase is done only when its
  acceptance checks pass. Then summarise what changed and suggest the commit message.
- Prefer small, readable code over clever abstractions. Comment the "why", not the "what".
- When unsure about OHIP behaviour, check the OpenAPI spec in docs/ohip-specs/ (if present)
  and say what you verified; do not guess field names.
- The spec is not proof of a request's shape. Before the first UAT post of an OHIP write operation,
  build the body from a working request: docs/ohip-templates/ or an Oracle Postman sample
  (`python tools/ohip_op.py <operationId>`, `/ohip-op`); without one, ask the user for it.
