# Build plan

Build one phase at a time. Each phase ends with its acceptance checks passing and a git
commit. Start every phase with `/phase go <number>` in Claude Code (see README.md).

Status legend: [ ] not started, [~] in progress, [x] done. Update this file as you go.

| Phase | Scope | Acceptance checks | Status |
| --- | --- | --- | --- |
| 0 | Bootstrap: finish the existing skeleton, CLI stub with `version`, `build.ps1` (build, vet, gofmt, test) | `go build ./...` and `go test ./...` pass; `gofmt -l .` prints nothing; `oxi2ohip version` prints a version | [x] |
| 1a | Config (`.env` + settings file), UAT guard, auth with token cache, hand-written token + `GET businessDate` calls | Unit tests for config validation, the UAT host rule and token caching (httptest server); `oxi2ohip ping` gets a token from UAT and prints the business date | [x] |
| 1b | `cmd/specconv` (Swagger 2 → OpenAPI 3) + `oapi-codegen` for the operations in docs/ohip-operations.md only; `ping` moves onto the generated client | `go build ./...`; generated code only for listed operation IDs; every ID in ohip-operations.md resolved against the specs (no "(verify)" left, user approves the doc edit) | [x] |
| 2 | OXI parsers + PAN masking + token-file loader | All files in testdata/samples parse; a test with in-code test PANs proves no 13–19 digit card number survives parsing; token file joins on reservationId + last4; struct round-trip tests | [x] |
| 3a | Mapping engine (offline) | Loads all mapping/*.json; `oxi2ohip mapping check --offline` on a frozen fixture copy (`go/internal/mapping/testdata/`) flags the LanguageMappings duplicates and the empty commission mapping; unit tests for each resolution rule | [x] |
| 3b | Cloud catalogue: load the reference lists once per run; write/read a snapshot file | `mapping check` (online) lists targets missing in the cloud; snapshot written to `testdata/catalogue/` after user review; offline resolution uses it | [x] |
| 4a | `/curate-expected profile` (user-reviewed, own commit) | User signs off every file in testdata/expected/profile/ | [x] |
| 4b | Profile transformer (memberships, preferences, UDFs in the create body) | `oxi2ohip transform profile <xml> --catalogue testdata/catalogue` matches testdata/expected/profile/*.json for every sample; no empty-string codes anywhere | [x] |
| 5a | Reservation core: stay, rates, guest counts, guests and stay profiles, payment methods with tokens, comments, alerts, traces, fixed charges, inventory items, transport, UDFs | `/curate-expected reservation` signed off; create-body golden check passes; card placeholder `{{token:<resvId>:<last4>}}` without a token file; no empty codes. Fixed charges, transport, payment windows and reservation UDFs wait for an export that contains them (user decision) | [x] |
| 5b | Packages, block link, routing (on create or update, as verified in rsv.json) | Golden check of `expected/reservation/<id>.put.json` where present; routing = one instruction per payee + folio window, no empty transactionCode. Routing shipped in the create body until 8b, which moved it to its own requests (`expected/reservation/<id>.routing.json`, decisions.md 2026-10-10); no sample needs an update body (rate-plan packages come with the rate code). Standalone packages and the block link wait for an export that contains them | [x] |
| 6a | Job store: schema, statuses incl. `inflight`, resume | Unit tests: state transitions, resume after kill, no blind create retry | [x] |
| 6b | Orchestrator + dry run | `oxi2ohip post --dry-run <folder>` writes the planned requests to a run folder; profiles always before reservations; bounded worker pool | [x] |
| 7a | Offline validation | `oxi2ohip validate <folder> --offline` reports unmapped codes, preference codes in several groups, child ages outside buckets, invalid names/emails/alternate names, cards without a token | [x] |
| 7b | Online pre-flight (report only) | `validate <folder>` also reports missing blocks and availability shortfalls (house + room type, per night); nothing is changed in the cloud | [x] |
| 8a | Live profile posting to UAT (+ AR account, commission account, cashiering details) | 2 profiles posted (user limit for UAT; a third, duplicate company came from a street-search bug, since fixed); re-run creates no duplicates | [x] |
| 8b | Live reservation posting to UAT (incl. packages, block link, routing) | 10 reservations posted; re-run creates no duplicates; routing accepted. Done on UAT 2026-10-10 with a test-only mapping copy (see decisions.md): 12 reservations posted, re-run skipped all, routing stored on 11 through `putRoutingInstructions` (the 12th holds a routing added by hand). No sample has packages to post or a block | [x] |
| 8c | Optional post-phases behind settings flags: room assignment + check-in, combine shares, cancellation sync; `report` | Each flag off = no call made; each flag on = works on UAT samples; `oxi2ohip report` shows counts per status and the error classes. Done for check-in, combine shares and `report`; cancellation sync moved to phase 11 | [x] |
| 8d | Blocks: OXI allotment exports (`allotment.fidelio.6.0`) → `postBlock` (search by code, then create), block profiles, room grid (allotted rooms + rates); reservations link to their block and wait for it | All OGP block samples parse (card masked, Windows-1252 read); golden check of `testdata/expected/block/`; no empty codes; blocks ending before the business date skipped with a warning; on UAT 1-2 blocks created, re-run creates none, attached reservations post with the block link and show as pickup | [x] |
| 9 | Desktop UI (Wails) + packaging | Five screens: Connection, Validate XML, Mapping, Validate with mapping, Post (with the three option checkboxes). `wails build` produces one exe | [x] |
| 10a | AI assistant: connection and safety | Connection through the Claude API (AI_API_KEY in .env) or a Claude Code / Codex detected on the PC; read-only tools with masking; save files the user asks for into runs/ai/<session>; MCP server (`oxi2ohip mcp`, also the app exe); chat screen. No card number or personal field in any tool result or transcript | [x] |
| 10b | AI assistant: mapping suggestions and explanations | `propose_mapping` with Accept / Reject in the Mapping screen (Suggest with AI); Explain on validation and post problems | [x] |
| 10c | AI assistant: acting agent, troubleshooting, Oracle docs | `dry_run`, XML field changes proposed by the assistant and applied by the app on Accept (with a backup), Troubleshoot run from problems and masked XML; web search limited to docs.oracle.com | [x] |
| 11 | Cancellation sync (decisions.md 2026-10-24) | Flag off = no cancel call; flag on: a reservation posted earlier is cancelled once, one the cloud lacks is created then cancelled, a re-run sends nothing, an unmapped reason blocks the create; on UAT one reservation created, exported as cancelled, cancelled with the mapped reason and V5 cancellation number. Done on UAT 2026-10-24: 501612 created as 910907 and cancelled (reason CXL, cancellation number 512140, read back with getReservation); its second cancelled copy ignored with a warning | [x] |
| 12 | Stay history: V5 Stay files → `postStayRecord` (decisions.md 2026-10-24) | All stay samples parse with nothing unread; unmapped codes are errors; a stay waits for its profiles; re-run posts nothing; on UAT 1-2 stays posted on migrated profiles and shown in their stay records. Done on UAT 2026-10-24: stay 2109241 posted as stay record 694280 on profile 7820426 (rate BAR1, revenue RM, CheckedOut), re-run sent nothing | [x] |
| 13a | Rate plans offline: OXI rate exports (`rate.fidelio.6.0`, root `RateHeader`) parser + `transform rate` (decisions.md 2026-10-25) | All rate samples parse with nothing unread; of several files with one rate code the highest OXI label wins; golden check of `testdata/expected/rate/` (create body + schedules, signed off by the user); no empty codes; schedules ending before the business date left out with a warning | [x] |
| 13b | Rate plans: job store, validate, dry run | `validate` reports unmapped codes, unknown packages and room types, a missing base rate, superseded versions; `post --dry-run` plans `getRatePlan`, `postRatePlan`, `postRatePlanSchedules` after profiles and before blocks; a rate whose base rate is neither in the cloud nor in the run waits | [x] |
| 13c | Rate plans live on UAT | One rate code posted (after the user confirms) and read back with its schedules; a rate code already in the cloud is matched and nothing is sent; re-run sends nothing. Done on UAT 2026-10-25: BNB created at HRSSG on B-DALY and read back with `rate show` (one schedule 2025-11-20 → 2026-12-31), a copy coded STANDARD matched with only a GET, re-run sent no rate request | [x] |
| 14a | Restrictions offline: OXI RAVR parser (`ravr.fidelio.2.0`, root `Ravr`), replay to net state, `transform restriction` (decisions.md 2026-10-25) | All RAVR samples parse with nothing unread; golden check of `testdata/expected/restriction/` (signed off by the user); no empty codes; open/clear events and past dates skipped with a reason; never a clear or delete call. Done 2026-10-25: 73 EH samples give no request (39 CLEAR_ALL with nothing to clear, 34 S_OPEN not confirmed); closings covered by the synthetic `go/internal/transform/testdata/ravr_closed/`; only Closed, ClosedForArrival and ClosedForDeparture can be sent until the RAVR unit / LOS field is confirmed | [x] |
| 14b | Restrictions: job store, validate, dry run | `validate` reports unmapped codes, unknown rate codes and room types or classes, blocks missing from the run and the cloud; `post --dry-run` plans restrictions after rates and blocks; a block restriction whose block is missing waits. Done 2026-10-25 on branch `phase-14b-restrictions`: synthetic closings plan 4 hotel restrictions (GET + POST each) and 1 block restriction that waits for GRP1 (planned with the cloud block ID once the store has it); a re-run plans nothing; one unmapped code plans none; the 73 EH samples plan none; the live `post` sends no restriction call before 14c | [x] |
| 14c | Restrictions live on UAT (needs an export with future closing restrictions) | 1-2 hotel restrictions and 1 block restriction posted after the user confirms, read back with GET; re-run sends nothing |. Done on UAT 2026-10-25 (HRSSG, business date 2025-11-20) with 3 synthetic RAVR files and the temporary mapping: Closed on rate BNB 2025-12-10..11, Closed for Arrival (house) 2025-12-15 and Closed on block EAS211125X (ID 159101) 2025-11-22 created and read back with `restriction show`; re-run skipped all 3 with no call; a new closing on BNB 2025-12-11 was matched with one GET and no POST | [x] |
| 15a | Packages offline: OXI package parser (`packages.fidelio.3.0`, root `Package`) + `transform package` (decisions.md 2026-10-25) | All package samples parse with nothing unread; of several files with one package code the highest OXI label wins; golden check of `testdata/expected/package/` (signed off by the user); no empty codes; with a business date, details ending before it left out and earlier starts moved to it (warnings) | [x] |
| 15b | Packages: job store, validate, dry run | `validate` reports unmapped transaction codes, unknown forecast groups, unknown calculation rules or posting rhythms, short descriptions over 40 characters; `post --dry-run` plans `getPackage`, `postPackage` after profiles and before rates; a rate whose package is in the run but not yet in the cloud waits | [x] |
| 15c | Packages live on UAT (`Newsamples/PackagesUATTest`: business-date aligned, SGD) | 1-2 packages posted after the user confirms and read back with `package show`; a package already in the cloud is matched with only a GET; re-run sends nothing | [x] |
| 16a | Utilities shell + Room status (docs/utilities-design.md): app shown as V5OC, sidebar with Connection on top and an oxi2ohip / Utilities tab bar, shared CSV screen (Check, Dry run, Post), CSV reader, `utility check/post` commands, job store kinds; hsk `putRoomRelatedStatus` | Room_Status sample parses; unknown status code and room are errors; dry run plans one call per status; on UAT 2-3 rooms set Dirty after the user confirms and read back with `getHousekeepingOverview`; re-run sends nothing. Done on UAT 2026-10-26 (HRSSG): rooms 0104, 0108, 0110 set Clean → Dirty in one putRoomRelatedStatus and read back (run 20261026-140831); re-posts sent no PUT (runs 140849, 141028; the call log holds the token request and the overview reads only); the KORA sample's 40 rooms are errors on UAT (rooms unknown) | [x] |
| 16b | Out of order / out of service (hsk `postOutOfOrderRooms`, `postOutOfServiceRooms`) | OO_OS sample parses; unmapped reason is an error; finished or past ranges Ignore; on UAT 1 OOO range created and read back; re-run sends nothing. Done on UAT 2026-10-26 (HRSSG, business date 2025-11-20): room 0202 set out of order 2025-12-01..2025-12-03, V5 reason RR mapped to RN in the working mapping, return Dirty, one postOutOfOrderRooms (HTTP 201) and read back with getOutOfOrderRooms (run 20261026-153801); re-post sent no POST (run 153819); the KORA sample's RR resolves to RN, its 36 rooms are errors on UAT (rooms unknown). Also: mapping codes reads the utility CSVs (Load V5 codes from export) | [x] |
| 16c | Deposit ledger (csh `postDepositPayment`) | Deposit_Ledger sample parses (DD-MON-YY dates); unmapped payment method is an error; reservation missing waits; on UAT a deposit on 1-2 reservations read back with TotalDepositPaid; re-run sends nothing | [ ] |
| 16d | Guest ledger (csh `postBillingCharges`, `postBillingPayment`; one charge code and one payment method from settings) | Guest_Ledger sample parses; not in house is an error; on UAT one in-house reservation gets a charge on window 1 and a credit on window 2, found again by `MIG-GL` reference; re-run sends nothing | [ ] |
| 16e | AR ledger (ars `postAROldBalances`) | AR_Ledger sample parses (quoted names); account missing waits; on UAT one account gets an old balance (and the partly paid case) read back with `getInvoicesPayments`; re-run sends nothing | [ ] |

## Out of scope until phase 8 is done
Events/catering as source entities (blocks: phase 8d; rates: phase 13; packages: phase 15; AR ledger:
phase 16e). The original tool supports them, but they were not used at the reference property.

## Out of scope (decided)
Raising sell limits and adding rooms to cloud blocks (allocationRange). Pre-flight reports
them; the hotel fixes them in OPERA Cloud. See docs/decisions.md.

## Known bugs of the original tool that tests must prevent
1. Empty commission code (`18%` unmapped) and empty language codes sent as "".
2. Routing instructions duplicated per folio window with empty transactionCode (all failed).
3. Null reference on attached CORPORATE/GROUP profiles (crashed conversion).
4. Memberships re-posted after create ("active membership exists").
5. Preference codes resolved to the wrong group when a code exists in several groups.
6. Profile search not URL-encoded (names with `*` and `/` gave HTTP 413).
7. Preference catalogue re-read for every profile; empty preference POSTs.
8. Full card numbers stored and posted (we post tokens only), and blind retries of a create
   (risk of duplicates).

## Open questions (user decides before the phase named)
- ~~Attached-guest profile updates from reservations (read-modify-write PUT): in or out? (before 8b)~~ Decided 2026-10-10: out, see decisions.md.
- ~~Duplicate-match policy for profiles (before 8a)~~ Decided 2026-10-09, see decisions.md.
- Are the 119 `FIX_ME` rate codes and the 136 packages folded into `TAX-IAN` intended? (before 5a)
- OXI elements named in the reverse-engineering report but absent from testdata/samples, so their
  position or children are unknown and the Go structs leave them out: reservation fixed charges
  (`ReservationFixedCharges`), `Services`, `PaymentWindows`, arrival/departure transport,
  `RouteToReservations`, child ages (`ReservationChildAges/@childAge`), reservation-level `Udfs`,
  profile `ProfRoutingInstructions`, `mfContact*`, `corporatePosition`. Need an export containing
  them. (before 4a for the profile fields, before 5a for the reservation fields)
- ~~Block missing at posting time: wait, or post without the block and re-attach later? (before the phase
  that brings an export with blocks)~~ Decided 2026-10-22: post without the block and link it once the
  block is posted, see decisions.md.
- Cards for reservations posted without a token file: when and how to add them once a token file
  exists (`getReservation` + `putReservation`). (not planned yet)
- Found in 8b, not fixed: `validate` does not flag an explicit mapping target that is missing in the
  cloud (only `mapping check` does); a failed job is retried only when its file changes (no retry
  option) (resolved 2026-10-23: every post tries it again, after reading the cloud; see decisions.md); reservations show status `Requested` on UAT, cause unknown. (before 8c)
- ~~Cancellation-sync input. Proposal: XMLs with cancelled status for reservations already in
  the job store. (before 8c)~~ Decided 2026-10-24, phase 11.
