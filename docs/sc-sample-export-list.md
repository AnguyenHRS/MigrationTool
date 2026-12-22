# S&C → OSEM: samples to export from OPERA V5

Status: **open** (2026-12-12). Needed for phase 60b and everything after it (docs/build-plan.md,
"Phase 60"; docs/osem-migration-study.md). Phase 60a (read side, `osem check`) is built. Phases
60c-60h cannot start until these samples are in. The 434 V5 block messages already in the repo
all have `mfCateringFlag` N, so none of them is a catering block.

Where to put the files: any folder, for example `Newsamples/SC/<type>/`. Phase 60b copies masked
versions into `testdata/sc/`.

Masking: as the existing samples in `testdata/` (guest and contact details). S&C messages are not
expected to carry card data; if one does, only the last 4 digits may stay (CLAUDE.md hard rule 2).

---

## A. OXI XML from V5 (an OXI resync)

Pick **one or two catering blocks** that cover as many cases of section D as possible, and export
these messages for them.

| # | Message | Schema | Needed for | Received |
|---|---|---|---|---|
| A1 | Block, with catering | `allotment.fidelio.6.0` | What V5 sends for catering on a block: `mfCateringFlag` = **Y** and the full `Catering` element | [ ] |
| A2 | Events of that block | `event.fidelio.4.0` | The event parser (60c): events, function space bookings, notes, revenue, sub and alternate events | [ ] |
| A3 | Items booked on those events | `inventroyitems.fidelio.1.0` (`ItemEvents`) | Items per event (60c) | [ ] |
| A4 | The block's account and contact profiles | `profile.fidelio` | The block can be created on HRSSG-UAT for the test posts (existing feature) | [ ] |
| A5 | Sales activities *(only if in scope)* | `activity.fidelio.4.0` | Activities (Phase 60, question 2) | [ ] |
| A6 | Catering revenue *(optional)* | `cateringrevenue.fidelio.1.0` | Shows whether it adds anything the event message lacks | [ ] |

Also record **how the resync was run**: per block or the whole property, and which OXI
interface and parameters. The study marks this unverified (osem-migration-study.md 2.4).

---

## B. SQL from the V5 database

Menus, menu items and catering setup have no OXI message, so they come from SQL, in two steps.

### B1. Table discovery, with the column lists

```sql
SELECT table_name, num_rows FROM all_tables
WHERE owner = 'OPERA'
  AND (table_name LIKE 'GEM%' OR table_name LIKE '%EVENT%' OR table_name LIKE '%MENU%')
ORDER BY 1;

SELECT table_name, column_id, column_name, data_type, data_length
FROM all_tab_columns
WHERE owner = 'OPERA'
  AND (table_name LIKE 'GEM%' OR table_name LIKE '%EVENT%' OR table_name LIKE '%MENU%')
ORDER BY table_name, column_id;
```

| # | Output | Received |
|---|---|---|
| B1a | Table list with row counts (first query) | [ ] |
| B1b | Column list of those tables (second query) | [ ] |

The result becomes `docs/sc-v5-tables.md` (phase 60b).

### B2. CSV extracts

Written from the B1 table list (the exact queries follow once B1 is in), one CSV each:

| # | Extract | Purpose | Received |
|---|---|---|---|
| B2a | Events by status and by start month (past and future); events with menus; events with items | Decides the scope (Phase 60, question 2) | [ ] |
| B2b | Menus and menu items booked on events, with price and attendees per event | Event menus (60d, 60g, 60i) | [ ] |
| B2c | Menus, menu items, menu classes, menu item classes | Catering setup: mapping or load (60d, 60e, 60k) | [ ] |
| B2d | Item classes and items, with quantities | Items and the inventory check before events (60e, 60h) | [ ] |
| B2e | Function spaces, setup styles, rental codes | Function space mapping (60e) | [ ] |
| B2f | Event types, revenue types, revenue groups | Event and revenue mapping (60e) | [ ] |

---

## C. From OPERA Cloud (HRSSG-UAT)

| # | What | Why | Received |
|---|---|---|---|
| C1 | One event built by hand on HRSSG-UAT (function space, setup, a menu, an item, a note, revenue), with its **event ID** | Saved with `osem show --event <id>` as the golden file (60b) | [ ] |
| C2 | A working **`changeEventResourceByMenu`** request (Postman, or a request taken from the OPERA Cloud UI) | Per-event menu price and attendees (60i). Oracle has no sample for it. | [ ] |
| C3 | A working **catering package on block** request (`postCateringPackage`) *(only if V5 uses packages)* | Catering packages (60h) | [ ] |

Oracle samples already exist for `postEvents` and `changeEventsResources`; those two are not needed.

---

## D. What the chosen block(s) should cover

| Case | Covered |
|---|---|
| One block **with rooms plus catering**, and one **catering-only** block | [ ] |
| A **master event with sub events** | [ ] |
| An **alternate event** | [ ] |
| Events in a function space with a **setup style and a rental code/amount**, one of them with a discount | [ ] |
| A **menu at its normal price**, and one with a **custom price or attendee count** | [ ] |
| A menu with an **ad-hoc (custom) menu item**, if V5 has them | [ ] |
| **Items** booked on an event, one of them deducting inventory | [ ] |
| **Event notes** | [ ] |
| **Revenue lines** (expected, guaranteed, forecast; actuals if history is in scope) | [ ] |
| One **cancelled or lost** event | [ ] |
| One **past event with postings** (only if history is in scope) | [ ] |
