# Build plan

Build one phase at a time. Each phase ends with its acceptance checks passing and a git
commit. Start every phase with `/phase go <number>` in Claude Code (see README.md).

Status legend: [ ] not started, [~] in progress, [x] done. Update this file as you go.

| Phase | Scope | Acceptance checks | Status |
| --- | --- | --- | --- |
| 0 | Bootstrap: go.mod, folder skeleton, CLI stub with `version`, CI-like `make`/script | `go build ./...` and `go test ./...` pass; `oxi2ohip version` prints a version | [ ] |
| 1 | Config + auth + OHIP client generation (only docs/ohip-operations.md) | Unit tests for config validation and token caching (with an httptest server); `oxi2ohip ping` gets a token from UAT and calls `GET businessDate` | [ ] |
| 2 | OXI parsers + PAN masking | All files in testdata/samples parse; a test proves no 13–19 digit card number survives parsing; struct round-trip tests | [ ] |
| 3 | Mapping engine + cloud catalogue cache | Loads all mapping/*.json; `oxi2ohip mapping check` lists unmapped and duplicate codes (it must flag the LanguageMappings duplicates and the empty commission mapping); unit tests for each resolution rule | [ ] |
| 4 | Profile transformer | `oxi2ohip transform profile <xml>` matches testdata/expected/profile/*.json for every sample; no empty-string codes anywhere in output | [ ] |
| 5 | Reservation transformer (incl. packages, routing, block link) | Same golden check for reservations; routing = one instruction per payee + folio window, no empty transactionCode | [ ] |
| 6 | Job store + orchestrator + dry run | `oxi2ohip post --dry-run <folder>` writes the planned requests to a run folder; resume after kill works; profiles always before reservations | [ ] |
| 7 | Pre-flight checks | `oxi2ohip validate <folder>` reports: unmapped codes, missing blocks, preference codes in several groups, child ages outside buckets, availability shortfalls, invalid names/emails | [ ] |
| 8 | Live posting to UAT + reconciliation | 10 profiles + 10 reservations posted to UAT; re-run creates no duplicates; `oxi2ohip report` shows counts per status and the error classes | [ ] |
| 9 | Desktop UI (Wails) + packaging | Five screens: Connection, Validate XML, Mapping, Validate with mapping, Post. `wails build` produces one exe | [ ] |

## Out of scope until phase 8 is done
Rates, packages, blocks, AR ledger, events/catering as source entities. The original tool
supports them, but they were not used at the reference property.

## Known bugs of the original tool that tests must prevent
1. Empty commission code (`18%` unmapped) and empty language codes sent as "".
2. Routing instructions duplicated per folio window with empty transactionCode (all failed).
3. Null reference on attached CORPORATE/GROUP profiles (crashed conversion).
4. Memberships re-posted after create ("active membership exists").
5. Preference codes resolved to the wrong group when a code exists in several groups.
6. Profile search not URL-encoded (names with `*` and `/` gave HTTP 413).
7. Preference catalogue re-read for every profile; empty preference POSTs.
