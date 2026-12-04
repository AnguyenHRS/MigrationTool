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
10. **Claude Code never posts to or tests in a Production environment; it may read it with
    GETs** (user, 2026-11-19; reads allowed 2026-11-30). This holds even when asked in the
    session. Production = `hotel.json` `"production": true`, a host not ending in `oc-test.com`,
    or not known to be UAT.
    - **Allowed on a production hotel folder:** file work in `hotels/<PRD>` (list, copy, compare,
      search; its `.env` only as `--env`, never read or changed), and the oxi2ohip commands that
      never call OHIP or read it with GETs only through the read-only client (`ohip.ReadOnly`:
      GET, HEAD and the token request; anything else is refused inside the client): `validate`
      (online or offline), `mapping check`, `catalogue snapshot`, `settings check`, `ping`,
      `post --dry-run`, `utility check|compare`, `utility post --dry-run`, `update
      list|template|check`, `update post --dry-run`, `rate|package|restriction show`, `ar
      accounts`, `monitor`, `probe`, `resolve check|template`, `report`, `audit`, `transform`,
      `emails check`, `version`, `license status|machine`.
    - **Never on production:** any write (`post` without `--dry-run`, `utility post`, `update
      post`, `resolve apply`, check-in, a POST/PUT/PATCH/DELETE through curl, Invoke-WebRequest
      or Postman), any test (`go test`, read-back tests, acceptance posts), `store`, `mcp`,
      `license install`, and scripts (python, node, executables) the hook cannot see into.
      Claude never sets or passes `ALLOW_PRODUCTION` (rule 7's switch is for the user; the app
      writes it into a production `.env`) and never changes an `.env` host. When unsure whether a
      target is UAT, stop and ask; production posts are done by the user, outside Claude Code.
    - Enforced by the PreToolUse hook `.claude/hooks/no-production.py` (`.claude/settings.json`):
      a Bash or PowerShell command that mentions `ALLOW_PRODUCTION` is denied; one that names a
      production hotel folder is denied when it writes or is not on the list above; an HTTP write
      to a host other than `*.oc-test.com` or localhost is denied. Never disable or work around
      the hook.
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
- **OPERA behaviour that is not clear is the user's decision** (user, 2026-12-04). When how OPERA
  V5 or OPERA Cloud behaves is not proven (by a spec, a working request, a UAT test or a record
  checked in the job store or the cloud), do not assume or guess and do not build, export or post
  on a guess. Stop, say what is known and what is not, give your suggestion with its reason, and
  ask the user for the final decision. Record the decision in docs/decisions.md.
- Never assume what a job store column or OPERA Cloud object means: check it on a known record
  before using it. A reservation's cloud ID is its own `create` job's `dst_id`; a `combineShare`
  job's `dst_id` is the partner it joined, never the leg (decisions.md 2026-12-04).
- Before handing over any V5 → OPERA Cloud ID mapping (CSV, report, export), check that no cloud
  ID is shared by two V5 records and report any that is. A duplicate is an error until proven
  otherwise, never explained away.
- Plan first for anything larger than one file; wait for approval before coding.
- Work one phase of docs/build-plan.md at a time. A phase is done only when its
  acceptance checks pass. Then summarise what changed and suggest the commit message.
- Prefer small, readable code over clever abstractions. Comment the "why", not the "what".
- When unsure about OHIP behaviour, check the OpenAPI spec in docs/ohip-specs/ (if present)
  and say what you verified; do not guess field names.
- The spec is not proof of a request's shape. Before the first UAT post of an OHIP write operation,
  build the body from a working request: docs/ohip-templates/ or an Oracle Postman sample
  (`python tools/ohip_op.py <operationId>`, `/ohip-op`); without one, ask the user for it.
