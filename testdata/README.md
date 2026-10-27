# Test data

| Folder | Contents | Who writes it |
| --- | --- | --- |
| samples/profile, samples/reservation | OXI XML inputs, card numbers masked (last 4 kept) | `tools/export_golden.py` |
| samples/reservation-ogp | OXI reservation XML from property OGP beyond the legacy set (phase 17), copied unchanged from `Newsamples/Reservation`. Stand-alone package (`Services`, code TAX-AA2; 17b): `1574686.xml` (ogp.reservation.1323171, package every night), `1422160.xml` (ogp.reservation.1324303, TimeSpan count one more than the ServicePrice dates). Fixed charge (transaction 1034, daily; 17c): `1580152.xml` (ogp.reservation.1323416, 4 of 5 nights), `1647909.xml` (ogp.reservation.1323492, arrival and departure day). Card numbers masked (last 4 kept), guest names not anonymized. No legacy output. Kept apart from samples/reservation, which the CLI and orchestrator tests count; TAX-AA2 is not in the shared `catalogue/` (the golden test adds it from `go/internal/transform/testdata/reservation-catalogue/`); the CLI sample tests skip this folder | Phases 17b and 17c, from `Newsamples/Reservation`, reviewed by the user |
| expected/reservation-ogp | Expected output of OUR tool per sample above: the create body (`<id>.json`) and, when the reservation has fixed charges, the postFixedCharges bodies (`<id>.fixedcharges.json`, a list). Hotel AJM, Bangkok time, no business date, no token file; no routing | Phases 17b and 17c, reviewed by the user |
| legacy/profile, legacy/reservation | What the ORIGINAL tool posted for each sample (POST body, and last PUT for reservations). Contains its bugs | `tools/export_golden.py` |
| expected/profile, expected/reservation | Curated expected output of OUR tool: legacy output with the known bugs fixed, cloud IDs replaced by `{{profile:<v5 id>}}` placeholders | Created in phase 4/5, reviewed by the user |
| samples/block | OXI allotment XML from property OGP (`<block code>.xml`), card numbers masked (last 4 kept). No legacy output: the original tool never created blocks | Phase 8d, from `Newsamples/Blocks`, reviewed by the user |
| expected/block | Expected `postBlock` body of OUR tool per block sample (hotel OGP, profiles as `{{profile:<v5 id>}}`) | Phase 8d, reviewed by the user |
| samples/rate | OXI rate XML from property KIBKK1 (`kibkk1.rate.<OXI label>.xml`): three distinct versions of rate code BNB (one past detail, two details, negotiated). No legacy output: the original tool never created rates | Phase 13, from `Newsamples/Rates`, reviewed by the user |
| samples/restriction | OXI RAVR XML from property EH (`eh.ravr.<OXI label>.xml`, labels 1565-1637): 39 house-level CLEAR_ALL and 34 block-level S_OPEN, all dated 2023-08-30 to 2023-10-07. No card or guest data. No legacy output: the original tool never posted restrictions | Phase 14a, from `Newsamples/Restriction`, reviewed by the user |
| expected/restriction | `result.json`: the result of `transform restriction` on the whole samples folder replayed as one export, offline (hotel EH, no business date): no request, every file in `skipped` with its reason. Closings are covered by the synthetic `go/internal/transform/testdata/ravr_closed/` until an export holds real ones | Phase 14a, reviewed by the user |
| expected/rate | Expected `postRatePlan` body (`<sample>.json`) and `postRatePlanSchedules` body (`<sample>.schedules.json`) of OUR tool per rate sample: hotel KIBKK1, offline (no business date, so past details are kept), codes resolved against `catalogue/` plus the test-only KIBKK1 lists in `go/internal/transform/testdata/rate-catalogue/` | Phase 13a, reviewed by the user |
| samples/package | OXI package XML from property EH (`eh.packages.<OXI label>.xml`), originals (VND, V5 dates): 1521 BENARAS (flat rate), 1533 BF4$ (a past and a future detail), 1538 BFADV (allowance, alternate, overage, profit and loss codes, forecast group), 1563 MINIBAR (per room, arrival night). No legacy output: the original tool never created packages | Phase 15, from `Newsamples/Packages`, reviewed by the user |
| expected/package | Expected `postPackage` body of OUR tool per package sample (`<sample>.json`): offline (no business date, so V5 dates are kept), codes resolved against `catalogue/` | Phase 15a, reviewed by the user |

Rules:
- Never put a full card number here. `export_golden.py` masks them; tests also check.
- `expected/` files change only when the user approves. Implementation sessions treat this
  folder as read-only.
- Keep the repository private: samples still contain guest names unless exported with
  `--anonymize`.
