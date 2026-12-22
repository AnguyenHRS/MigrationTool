# Utilities design: ledgers, OOO/OOS, room status

Design for the **Utilities** group of the desktop app (phases 16a–16e of build-plan.md). Each
utility reads one V5 report export (CSV) and posts it to OPERA Cloud. Samples:
`Newsamples/Utilities/` (real guest names: never copied to `testdata/` unmasked).

The original tool had these screens and tables (`ArLedgerData`, `GuestLedgerData`,
`DepositLedgerData`, `OutOfOrderData`, `OutOfServiceData`; reverse-engineering-report.md L52, L152),
but they held no data at the reference property, so there is no legacy traffic to copy. Every
operation and field below was checked in `docs/ohip-specs/property/v1/*.json` (2026-10-26). The specs
mark **no request body field as required**; what OPERA really needs is confirmed on UAT in each phase.

## 1. Shared design

### Application name
The desktop app is shown as **V5OC** (user request 2026-10-26): window title (`go/main.go:70`, and
"V5OC - AI assistant" at :74), page title (`go/frontend/index.html:6`) and sidebar title
(`AppShell.tsx:68`). Only what the user sees changes: the exe (`oxi2ohip-ui`, `wails.json`), the CLI
`oxi2ohip`, the Go module, `runs/oxi2ohip-ui.json` / `.log` and the WebView data folder keep their
names, so settings, the job store and scripts keep working.

### Sidebar
From top to bottom (under the title V5OC):
1. **Connection**, unnumbered, always visible: it serves both groups.
2. A **tab bar** with two tabs, **oxi2ohip** and **Utilities**. Only the selected tab's items are listed.
   - oxi2ohip: the migration screens in working order, numbered 1–4: Validate XML, Mapping,
     Validate with mapping, Post.
   - Utilities, unnumbered: Guest ledger, Deposit ledger, AR ledger, Out of order / service (OO/OS),
     Room status.

Implementation: `go/frontend/src/AppShell.tsx:12` (`screens` const) becomes Connection plus two groups;
AppShell keeps the `screen` state and adds `group` (`'oxi2ohip' | 'utilities'`), saved with the export
folder in `runs/oxi2ohip-ui.json`. Switching tab opens the last screen used in that group. The tab bar is
a `role="tablist"` with two `role="tab"` buttons. Screens stay mounted and hidden, each in
`ScreenBoundary`, as today. The comments that say "the five screens" (AppShell.tsx:10, main.go:1-3) change too.

### Screen layout (all five)
1. **CSV file** picker (`App.Browse` file variant) and the hotel shown from `.env`.
2. **Check**: parse, offline rules, then read-only lookups in OPERA Cloud. Result table, one row per
   CSV line: key, values, resolved cloud target (reservation ID, account ID, room), status
   `Ready` / `Error` / `Done` (already in the cloud) / `Ignore` (nothing to post), and the problem.
   Filters by status; totals per currency for the ledgers.
3. **Dry run**: the planned requests (same files as `post --dry-run`).
4. **Post**: confirm modal naming hotel, number of rows and total amount; log panel, Stop button.
5. **Result**: summary counts, problem table, `report.csv` in the run folder.

The Post gate opens only when the last Check has no `Error` row (the same rule as "Validate with mapping").

### CLI (to add to cli-contract.md)
| Command | Output |
| --- | --- |
| `utility check <kind> <csv>` | JSON list of rows: `{ "key", "line", "status", "target", "problem", "severity" }`; exit 1 when a row has an error |
| `utility post --dry-run <kind> <csv>` | `runs/<time>/requests/<seq>-<kind>-<key>.json`, `problems.json`, `summary.json` |
| `utility post <kind> <csv>` | summary JSON: `created`, `done`, `failed`, `ignored`, `invalid`, `waiting`; `report.csv` |

`kind` = `guest-ledger`, `ar-ledger`, `deposit-ledger`, `ooo-oos`, `room-status`. Global flags as every
command (`--env`, `--settings`, `--mapping`, `--store`, `--catalogue`). The UI calls it in-process
through `App.command` like every other action.

### CSV reader
- Generalise the header-index approach of `go/internal/tokens/tokens.go` (`columnIndex`: columns in any
  order, missing column = error naming it). `encoding/csv` with quoted fields (AR_Ledger has commas in
  account names, unquoted header). UTF-8 with or without BOM.
- Dates: ISO `2026-08-12` and Oracle `18-AUG-26` (Deposit_Ledger). Amounts parsed as decimals (no float
  for money); sent with the currency of the row.
- `RESORT` (when present) must be one hotel per file; the post goes to the `.env` hotel (UAT guard unchanged).

### Job store and re-runs
One job per row key (`entity` = kind, `src_id` = key below). Every post reads OPERA Cloud first and
sends nothing for a row already there (decisions 2026-10-23). A `postingReference` marker
(`MIG-…`) makes ledger postings findable. Guest names are never stored or logged: only
confirmation numbers, rooms and account numbers.

Ledger lines posted by an earlier run (phase 62a, decisions.md 2026-12-22) are compared with OPERA Cloud on the
job's record (`DstID`), also when their amount is now 0 in V5: the same amount = `Done`; another amount or no posting
with the reference = error with both amounts, corrected by hand. They never become `Ready`: the tool does not post a
difference. `utility compare` keeps its own rules (6a).

### Mapping
Rooms through `RoomsMapping.json`; payment methods through `PaymentTypesMapping.json`; OOO/OOS reasons
through the optional `OutOfOrderReasonsMapping.json` (cloud list: lov `getListOfValues` name `OOSReasonsConfig`; UAT HRSSG has 28 reasons, not RR).
An unmapped code is an error before posting (hard rule 1). Adding the new file to `mapping/` and filling
codes are the user's call.

## 2. Room status (phase 16a)
| | |
| --- | --- |
| CSV | `RESORT, ROOM, ROOM_STATUS` (sample: 40 rooms, all `DI`) |
| Key | room |
| Status codes | `CL` → `Clean`, `DI` → `Dirty`, `IP` → `Inspected`, `PU` → `Pickup` (enum `housekeepingRoomStatusType`); other codes = error |
| Read first | hsk `getHousekeepingOverview` `GET /hsk/v1/hotels/{hotelId}/housekeepingOverview` (`fromRoomNumber`, `toRoomNumber`, `limit`, `offset`); status at `housekeeping.housekeepingRoomStatus` |
| Post | hsk `putRoomRelatedStatus` `PUT /hsk/v1/hotels/{hotelId}/rooms/status`, one call per target status: |

```json
{ "roomList": [ { "roomId": "0101" }, { "roomId": "0102" } ], "housekeepingRoomStatus": "Dirty" }
```
Rules: room unknown in the cloud = error; same status already = `Done`; room out of order / service in
the cloud = `Ignore` (warning: OPERA keeps its OOO status).

## 3. Out of order / out of service (phase 16b)
| | |
| --- | --- |
| CSV | `RESORT, ROOM, REASON_CODE, BEGIN_DATE, END_DATE, ROOM_STATUS, RETURN_STATUS, REPAIR_REMARKS, COMPLETED_DATE` (sample: 36 rooms, all `RR`, `OO`, return `DI`) |
| Key | room + begin date |
| Endpoint | `ROOM_STATUS` `OO` → hsk `postOutOfOrderRooms` `POST /hsk/v1/hotels/{hotelId}/rooms/outOfOrderRooms`; `OS` → `postOutOfServiceRooms` (`.../outOfServiceRooms`) |
| Read first | hsk `getOutOfOrderRooms` / `getOutOfServiceRooms` (`startDate` required, `endDate`, `roomId`; at most 90 days per call): `room[].outOfOrder[]{reasonCode, start, end, returnStatus}` |

```json
{ "criteria": { "roomRangeList": {
    "roomIds": ["PR001", "PR003"],
    "roomOutOfOrder": { "reasonCode": "RR", "repairRemarks": "...", "returnStatus": "Dirty",
                        "start": "2026-08-18", "end": "2026-09-15" } } } }
```
Rows with the same type, reason, dates, return status and remark are grouped into one call.
Rules: `COMPLETED_DATE` set or end before the business date = `Ignore`; start before it = moved to the
business date (warning); remark cut at 2000 characters (warning); reason unmapped = error; an existing
cloud range of the same kind and reason covering ours = `Done`; any other OO/OS range touching the dates = error (decisions.md 2026-10-26). The spec example uses `"PickUP"`, the enum says `Pickup`: we send the enum.

## 4. Deposit ledger (phase 16c)
| | |
| --- | --- |
| CSV | `RESORT, RESV_NAME_ID, GUEST_NAME, GUEST_FIRST_NAME, ROOM_TYPE, ARRIVAL, DEPARTURE, CONFIRMATION_NO, CURRENCY, TOTAL_DEPOSIT_AMT, TOTAL_PAID_AMT, LAST_PAID_DATE, PAYMENT_METHOD, EXTERNAL_REFERENCE_TYPE, EXTERNAL_REFERENCE` (sample: 758 rows, KORA, BTN, `CS` ×757, `BOBLU` ×1) |
| Key | V5 reservation ID (`RESV_NAME_ID`) |
| Find reservation | the job store's (by `RESV_NAME_ID`), else rsv `getHotelReservations` `externalReferenceIds` = `RESV_NAME_ID` with `externalSystemCodes` `PMSID` (migrated reservations carry it). The V5 CONFIRMATION_NO is not OPERA Cloud's; it only goes into the posting reference (phase 16c) |
| Read first | rsv `getReservation` `fetchInstructions=TotalDepositPaid` (`totalDepositPaid` ≥ TOTAL_PAID_AMT = `Done`; for a line an earlier run posted it must be equal, phase 62a) |
| Post | csh `postDepositPayment` `POST /csh/v1/hotels/{hotelId}/reservations/{reservationId}/depositPayments` |

```json
{ "criteria": { "hotelId": "HRSSG", "reservationId": { "id": "910907", "type": "Reservation" },
    "paymentMethod": { "paymentMethod": "CA" },
    "postingAmount": { "amount": 147601.24, "currencyCode": "BTN" },
    "postingReference": "MIG-DEP 323443", "postingRemark": "V5 deposit paid 2026-07-30",
    "folioWindowNo": 1 } }
```
Rules: the cashier and the payment method come from the settings (`cashierId`, `migrationPaymentMethod`: the hotel's "deposit forward" method; Connection screen, decisions.md 2026-10-26); the V5 method only goes into the remark;
reservation not found = waits (posted later, after the reservation migration); arrival before the
business date = `Ignore`; currency ≠ the reservation's currency = error; TOTAL_PAID_AMT 0 = `Ignore`;
a partial deposit already in OPERA Cloud = error (checked by hand, never topped up). Only the
paid amount is posted; TOTAL_DEPOSIT_AMT (the request) comes from the deposit policy of the
reservation. Card payments (a card method) need a token as for reservations; without one = error.

## 5. Guest ledger (phase 16d)
| | |
| --- | --- |
| CSV | `CONFIRMATION_NO, EXTERNAL_REFERENCE_TYPE, EXTERNAL_REFERENCE, CURRENCY, GUEST_BALANCE, FOLIO_VIEW, GUEST_FIRST_NAME, GUEST_NAME, ROOM, RESV_STATUS, COMPUTED_RESV_STATUS` (sample: 29 rows, 12 reservations, windows 1–4, 8 negative, all CHECKED IN, no RESORT column) |
| Key | confirmation number + folio window |
| Find reservation | by `RESV_NAME_ID` (job store, else PMSID) when the export has it, else the reservation in house in `ROOM` (via RoomsMapping; getHotelReservations roomId + searchType InHouse). Migrated reservations carry only PMSID/GUESTID (the V5 reservation ID), not the V5 confirmation number or the ORS reference. It must be `InHouse` (folios exist only after check-in) |
| Read first | csh `getGuestsTransactions` `GET /csh/v1/hotels/{hotelId}/transactions` (`reservationList`, and since phase 62a `includeTransactionsWithFolioNo` and `includeTransactionsWithARInvoiceNo`; filtered on `MIG-GL ` by the tool, UAT refuses `referenceNumberWildCard`). The line's reference already there = `Done`, another amount = error (phase 62a). Not proven: the postings of a guest who has checked out |
| Every balance (decisions.md 2026-12-01) | csh `postBillingCharges` `POST .../reservations/{reservationId}/charges`: `criteria{charges{transactionCode, price{amount, currencyCode}, postingQuantity: 1, folioWindowNo, postingReference, postingRemark, usePackageAllowance: false, applyRoutingInstructions: false}, reservationId{idContext OPERA, id, type}, cashierId, hotelId, postIt: false}`; `charges` is one object, as the hotel's template (the spec's array gets HTTP 500 on UAT); `price.amount` keeps the V5 sign, so a credit (balance < 0) is a negative charge on the same code, never a payment |

User decisions 2026-10-26, amended 2026-12-01: every line, charge or credit, uses settings
`migrationTransactionCode` (Guest Balance Forward; UAT: 9451 AR Balance Forward) under `cashierId`
(Connection screen); checked against getTransactionCodesLOV and Cashiers. The payment method
`migrationPaymentMethod` is the deposit ledger's only. Reference `MIG-GL <conf>/<window>`.
The Cashiers list (filtered on HotelCode) holds only cashiers attached to a user; a settings
cashier not in it is looked up by ID with getCashiers, so an interface cashier (PDXSIN 9997)
is accepted (decisions.md 2026-11-30).
Rules: balance 0 = `Ignore`; not in house = error; the window must exist or be creatable (1–8).

## 6. AR ledger (phase 16e)
| | |
| --- | --- |
| CSV | `RESORT, ACCOUNT_NO, ACCOUNT_NAME, TRX_DATE, INVOICE_NO, FOLIO_NO, AMOUNT, CURRENCY, OPEN` (sample: 28 invoices, PURI, THB, 6 accounts, 1 partly paid) |
| Key | account number + invoice number |
| Find account | ars `getAccounts` `GET /ars/v1/accounts` (`accountNo`, `hotelIds`) |
| Read first | ars `getInvoicesPayments` `GET /ars/v1/invoicePayments/accounts/{accountId}` (`invoiceNo`, `folioNo`, `reference`, `inclZeroBalance`; at most 50 per page). The line's reference already there = `Done`, another amount = error, compared with the sign (phase 62a) |
| Post | ars `postAROldBalances` `POST /ars/v1/oldBalances` (no hotel in the path; hotel in `accountId.hotelId`) |

```json
{ "oldBalances": [ {
    "accountId": { "hotelId": "HRSSG", "accountNo": "CO001", "accountId": { "id": "12345", "type": "Account" } },
    "posting": { "date": "2026-08-12", "folioNo": 13190876,
                 "amount": { "amount": 2960140.43, "currencyCode": "THB" },
                 "paid":   { "amount": 0, "currencyCode": "THB" },
                 "postingReference": "41193", "postingRemark": "V5 invoice 41193" } } ] }
```
**Superseded where they differ by decisions.md (phase 16e row) and the hotel's template docs/ohip-templates/postAROldBalances.jsonc:** the open balance is the amount, `paid` is empty, the account's profile, ID and name come from `getAccounts`, the reference is `MIG-AR <invoice>`, the cashier is sent; a negative OPEN is posted as a credit old balance (phase 45a; was an error); `RESORT` is optional (the hotel's export query has none).

User decision 2026-10-26: old balances (OPERA's "old balances from external accounting systems"),
not `postInvoice`: the invoice keeps its V5 date, folio number, amount and paid part
(`paid` = AMOUNT − OPEN). Rules: account missing in the cloud = waits (AR accounts come with the profile
migration, phase 8a); OPEN ≤ 0 = `Ignore`; ACCOUNT_NAME is only shown, never sent. The spec gives
`posting.date` `format: date` with `maxLength: 8`, as for other dates: the format is checked on UAT.

AR accounts from a list (phase 22d, decisions.md 2026-11-20): with `arAccounts` off the accounts come from the hotel's list (Update OPERA Cloud, Create AR accounts). A line whose account is neither in OPERA Cloud nor created from the list (no `arAccount` row) is then `Ignore` ("not migrated"); a listed account under a new number is found through its `arAccount` row, as a hand-resolved one.

### 6a. Check against the V5 reports (phase 16f)
The hotel's printed V5 reports prove that the export holds everything V5 shows and that OPERA
Cloud now holds the same balances. `utility compare <kind> <csv> <report.pdf>` (Utilities screens:
"V5 report" + "Compare with V5 report") is read-only.

| Report | Line key | Amount | Match to the CSV | Match to OPERA Cloud |
| --- | --- | --- | --- | --- |
| AR Detailed Aging | account number (group header) + invoice number | `Total` (open, all aging buckets) | `ACCOUNT_NO` + `INVOICE_NO` → `OPEN`; a line without invoice number (`*AR Payment CL`) by account and amount, the post date breaking a tie | the MIG-AR old balance's amount |
| Deposit Ledger | Conf.No. | Deposit Balance (printed as a credit, `- n`) | `CONFIRMATION_NO` → `TOTAL_PAID_AMT` | `totalDepositPaid` |
| Guest Ledger | Conf. No. | Balance (all windows) | `CONFIRMATION_NO` → sum of `GUEST_BALANCE` | sum of the MIG-GL postings |

The PDF draws each column as its own text block, so the rows are rebuilt from glyph positions
(`internal/v5report`, library `github.com/ledongthuc/pdf`): one baseline is one line, a gap starts a
cell, a cell belongs to the column whose header it sits under. Name columns are never read. Invoice
and confirmation numbers are digits in V5; letters and `-` are taken too (UAT test data such as
`UAT16E1`), a space is not. A
report whose lines do not add up to a printed total is refused. The dates are read as dd/mm/yy (the
samples' format) and only break a tie. The reports print no currency: the CSV's currencies are
shown. Real samples stay in `Newsamples/` (not in git, they hold guest names); tests use masked
lines and a tiny generated PDF.

**Money only in OPERA Cloud (phase 62b, decisions.md 2026-12-22).** A line posted by an earlier run that V5
has settled since is in neither the report nor the CSV; the job store still knows it. Every done ledger job whose
key is not in the CSV, or has 0 there, is read on its `DstID` (`internal/utility/leftover.go`):

| OPERA Cloud has | V5 report | Row |
| --- | --- | --- |
| an amount | nothing, or 0 | `Only in OPERA Cloud`, corrected by hand |
| an amount | an amount | `Missing in CSV`, `CSV differs` or `Cloud differs` as before, with the OPERA Cloud amount |
| nothing, or 0 | any | no row of its own |
| not readable | any | `Error` with the reason (`Missing in CSV` keeps its status and adds the reason) |

Guest windows count in their reservation's amount and are named in the text. A deposit's confirmation number comes
from the reservation's `create` job. `compare.json` keeps the file hashes and `readAt`, so a later check can tell
whether the comparison still holds.

**The check in Step 6 Verify (phase 62c, decisions.md 2026-12-22).** "Ledgers match V5" passes when all three ledgers
pass. It reads the newest `compare.json` of each ledger, the job store and `hotel.json`, never OPERA Cloud. The first
row that applies decides (`internal/monitor/gate_ledgers.go`; the files are read in `internal/ui/ledgers.go`):

| Situation | Result |
| --- | --- |
| the job store cannot be read | fails, with the error |
| "not used", but lines were posted, or the newest comparison has V5 amounts | fails, with the number of lines |
| "not used" otherwise | passes |
| no comparison, or one from before 62b (no `readAt`) | fails: not compared with the V5 report |
| `readAt` is not after the ledger's last posted line | fails: compared before the last posting |
| the CSV or the report has another hash now, or cannot be read | fails: the file changed since the comparison |
| no difference and nothing left out | passes |
| accepted with a reason, and still the same differences | passes, with the counts and the reason |
| otherwise | fails, with the number of differences, errors and lines left out |

The files are those chosen on the ledger's screen; when none is chosen there, those named in `compare.json`. The
decisions are in `hotel.json` under `ledgers`, one per ledger: `notUsed`, or `reason` with the `fingerprint` of the
accepted differences and the `run`.

### 6b. Room status and OO/OS against the V5 Room Status report (phase 20e)
`utility compare room-status|ooo-oos <csv> <Room_Status.txt>` (read-only; screens: "V5 report (TXT)" +
"Check against V5 report"). The report is the V5 Room Status report saved as delimited data: tab-separated,
a header line, one line per room and section. Only `QUERY_TYPE` ALL is read (BLOCKED and DUE OUT repeat
rooms); the `LOGO` line and the empty end are skipped. It prints no date: it is taken as printed on the
hotel's business date (decisions.md 2026-11-08). A report of another RESORT than the export is refused.

| Utility | Rows | Report | CSV | OPERA Cloud |
| --- | --- | --- | --- | --- |
| Room status | every report room, and CSV lines not on the report | `ROOM_STATUS` | `ROOM_STATUS` | housekeeping status (`getHousekeepingOverview`) as V5 code |
| OO/OS | rooms OO or OS on the business date in any source | `ROOM_STATUS` OO or OS | a range not completed covering the date | an OO/OS range covering the date |

Room status: a report room OO or OS is `Ignored` (the OO/OS utility compares it); a cloud room kept out of
order is `Cloud differs`. OO/OS: only the kind is compared (the report has no reason or dates); a CSV range
starting later is `Ignored`. Totals: rooms per status on the report, in the CSV and in OPERA Cloud.

## 7. OHIP operations to add (docs/ohip-operations.md, per phase, after user approval)
| Phase | Module | Operations |
| --- | --- | --- |
| 16a | hsk (new generated package) | `putRoomRelatedStatus`, `getHousekeepingOverview` |
| 16b | hsk | `postOutOfOrderRooms`, `postOutOfServiceRooms`, `getOutOfOrderRooms`, `getOutOfServiceRooms` (the reasons come from lov `getListOfValues` `OOSReasonsConfig`, already generated; rmcfg is not needed) |
| 16c | csh | `postDepositPayment` (rsv `getHotelReservations`, `getReservation` already listed) |
| 16d | csh | `postBillingCharges`, `postBillingPayment`, `getGuestsTransactions`, `getTransactionCodes` |
| 16e | ars | `postAROldBalances`, `getInvoicesPayments` (`getAccounts` already listed) |

Also available, not planned: `postDepositPaymentByExtId` (deposit by external reference, no lookup),
`postChargesAndPayments` (charges and payments in one call), `completeOutOfOrderRooms`,
`postInvoice` / `postChargesToAR`, csh `getFolio` (window balances, a possible read-back for 16d).

## 8. Open points (user decides before the phase)
| Phase | Question |
| --- | --- |
| 16b | Mapping for OOO reason `RR`; add `OutOfOrderReasonsMapping.json` to `mapping/`? |
| 16c | Payment-method mapping for `CS` and `BOBLU`; post a deposit for a reservation not yet migrated (wait) or refuse? |
| 16d | Values of `guestLedgerChargeCode` and `guestLedgerPaymentMethod`; cashier ID for postings (if OPERA asks for one) |
| 16e | Old-balance posting date: V5 TRX_DATE as is, or the business date? |
| all | UAT test copies: the samples are KORA (BTN) and PURI (THB), UAT is HRSSG. Masked test copies with UAT rooms, reservations and accounts go in `runs/`, never in `testdata/` |
