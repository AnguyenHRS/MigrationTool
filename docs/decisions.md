# Decisions

Record each decision once: date, decision, reason. Newest first.

| Date | Decision | Reason |
| --- | --- | --- |
| 2026-10-08 | Mapping file `migrateAsIs`: `true` skips the mapping and sends the V5 code unchanged; `false` (default, and the value in all 44 current files) applies the resolution order of hard rule 4. A missing key means `false` | User decision before phase 3a |
| 2026-10-08 | OXI masking at parse: card-number fields are always masked to X + last 4. Every other string is masked where a Luhn-valid 13-19 digit number (whole digit groups, single space/dash separators) appears, except identifier fields (membership accountID, document docNumber, phoneNumber, reference numbers, reservationID, mfResortProfileID, mfConfirmationLegNo) | Guests type cards into comments; identifiers such as a 14-digit membership number may pass the Luhn check by chance and must not be corrupted |
| 2026-10-08 | OXI files must be UTF-8 (a BOM is accepted); other encodings are refused with an error | All exports seen are UTF-8; add conversion only when an export needs it |
| 2026-10-08 | Unknown OXI elements are ignored by the parser; phase 7 validation reports them as warnings | encoding/xml drops unknown elements silently; reporting belongs to validation |
| 2026-10-08 | `go/cmd/specconv` reads docs/ohip-operations.md as the only list of operations; it keeps only those, folds `basePath` into the paths and removes the shared header parameters (authorization, x-app-key, x-hotelid, x-request-id, x-originating-application, x-externalsystem, x-hubid, externalData, Accept-Language) | One source of truth for the operation list; `ohip.Client` sets the headers on every call, so per-operation header fields would only add noise |
| 2026-10-08 | Generated OHIP code lives in one package per spec (`go/internal/ohip/gen/<spec>/`); oapi-codegen is pinned through the go.mod `tool` directive and run with `go tool oapi-codegen` | Each spec defines its own model names, which clash in one package; the tool directive pins the generator version |
| 2026-10-08 | Go CLI uses the standard library `flag` package (one FlagSet per command; global flags accepted before or after the command), not cobra | Eight commands; no dependency needed |
| 2026-10-08 | `.env` holds connection keys and `ALLOW_PRODUCTION` only; behaviour options live in settings.json. Behaviour keys left in `.env` are ignored with a warning | One place per setting; cli-contract.md defines the settings file |
| 2026-10-08 | OAuth token is reused until 60 s before its `expires_in` and never kept longer than 5 hours, whichever comes first | User asked for a 5-hour refresh; honouring `expires_in` avoids 401s when the gateway issues shorter tokens (typically 1 hour) |
| 2026-10-08 | Cards are posted as tokens from a payment-provider token file (CSV, see cli-contract.md). Reservation `paymentCard`: `cardNumber` = token, `cardOrToken: "Token"`, `cardNumberLast4Digits`, `expirationDate`. A card with no matching token is not posted: its payment method is dropped and validation reports a warning. Profile cards stay unposted | The V5 export has no tokens and is masked at load; OHIP's only tokenization API (eComm eToken) is an interactive card form, unusable for bulk. Verified `resPaymentCardType` in rsv.json |
| 2026-10-08 | OHIP clients: `go/cmd/specconv` converts the needed Swagger 2.0 files in docs/ohip-specs/property/v1/ to OpenAPI 3 (kin-openapi `openapi2conv`) into `go/internal/ohip/spec/`, then `oapi-codegen` generates only the operation IDs listed in ohip-operations.md | All 45 spec files are Swagger 2.0; oapi-codegen reads OpenAPI 3 only |
| 2026-10-08 | Room assignment + check-in, combine shares and cancellation sync are optional post-phases, each behind a settings flag (default off); phase 9 shows them as checkboxes on the Post screen | Needed at some properties, risky to run by default |
| 2026-10-08 | Raising sell limits and adding rooms to cloud blocks are out of scope. Pre-flight reports availability shortfalls and missing blocks; the hotel fixes them in OPERA Cloud | The original's partial auto-raise caused more failures than it fixed; cloud inventory belongs to the hotel |
| 2026-10-08 | UAT detection: the OHIP URL host must end in `oc-test.com`. Any other host is refused unless `ALLOW_PRODUCTION=true` | Makes hard rule 7 testable |
| 2026-10-08 | A create is never retried blindly. After a timeout or 5xx on a POST the job is marked `inflight`; the next attempt first searches (reservations by external reference PMSID, profiles by the duplicate search) and only creates if nothing is found. 409 retries apply to PUT only | A blind retry of a create makes duplicates |
| 2026-10-08 | Offline `transform` resolves the "same code exists in cloud" rule against a catalogue snapshot (`--catalogue`). Golden files are built against `testdata/catalogue/` | Rule 4 needs the catalogue; transform must work offline |
| 2026-10-08 | Masking tests may use well-known test PANs (e.g. 4111111111111111) built inside test code, never stored in files under testdata/ | Proving masking needs an unmasked input; real PANs stay banned |
| 2026-10-08 | Go 1.27 minimum (as in go/go.mod) | go.mod already requires it |
| 2026-10-08 | Where the reverse-engineering report differs from this file (stack, secrets in OS keychain, sell limits, card handling), this file wins | The report is an evidence record of the original tool |
| 2026-10-06 | Go is the primary implementation; Python is optional for cross-checking | Single exe for hotel servers, simple concurrency, readable code |
| 2026-10-06 | Keep the original mapping-file format | Existing project mappings load unchanged |
| 2026-10-06 | SQLite via modernc.org/sqlite (pure Go) | No C compiler needed on Windows |
| 2026-10-06 | Card numbers masked at load (last 4 kept) | Original tool stored full PANs in XML copies, DB and logs |
| 2026-10-06 | Create profiles in one POST (no create-then-PUT) | Original made about 9 calls per profile; 3 are enough |
| 2026-10-06 | UAT only until phase 8 passes | Safety |
