# probe: OXI capture and V5 Oracle extract

`probe` collects the V5 data for a migration next to today's OXI XML export. It follows the
design doc "OXI probe and Oracle extract source: research and design" (2026-12-12). It has
four parts:

1. **Oracle extractor** (`probe extract`): a read-only extract of the V5 database. It runs
   `pms_p.initialize` for the hotel, reads the business date, then the future reservations,
   in-house reservations, block grid and active block count. The future, in-house and block count
   queries are the hotels' own report SQL (decisions.md 2026-12-14). Results go
   to probe.db and to CSVs with today's names and headers (`Future_Reservation.csv`, `Inhouse.csv`,
   `Blocks_Inventory.csv`), so the migration tool reads them unchanged.
2. **OXI capture** (`probe listen`, `probe watch`, `probe replay`): OXI messages go into probe.db,
   either over HTTP from the OXI processor or from an export folder. With the folder bridge, each
   new message is also written as a file in the layout the tool reads today.
3. **Gap-to-resync list** (`probe check`): compares the newest OXI message of each record with the
   latest extract. It writes `gaps.csv` and the resync lists (`resync_reservations.csv` with
   From–To ranges, `resync_blocks.csv`).
4. **Access Bridge inspect** (`probe inspect`, `probe-inspect.exe`): a look-only view of what the
   Java Access Bridge sees in the OPERA client. It is the first step before any automation of the
   Resync form.

The probe never writes to V5 and never calls OPERA Cloud. The migration tool (oxi2ohip) is not
changed. It reads the probe's CSVs and bridge files from the hotel folder as it reads today's.
Reading probe.db directly (way B in the design doc) comes later, after one hotel has run end to
end.

## Build

Run from `go/`:

```
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o bin/probe.exe ./cmd/probe
CGO_ENABLED=0 GOOS=windows GOARCH=386   go build -o bin/probe-inspect.exe ./cmd/probe-inspect
```

`probe-inspect.exe` is the inspect command on its own, built for 32-bit Windows, because the
OPERA client's Java is often 32-bit and the Access Bridge DLL must match. The full probe cannot
be built for 386 because its spreadsheet library needs 64-bit.

## Settings

Copy `probe.env.example` to `probe.env` and fill it in. Never commit `probe.env`. Every command
takes `--env <file>`. The default is `probe.env` in the current folder. Passwords never print,
and errors name the setting, never its value.

## Commands

| Command | What it does |
| --- | --- |
| `probe extract [--kinds future,inhouse,block,blockcount] [--every 2h]` | Session set-up, business date, then each extract, into probe.db and CSVs (the block count has no CSV) |
| `probe listen` | HTTP listener for OXI. Also runs the folder watch when `PROBE_WATCH_DIR` is set |
| `probe watch` | Watches the OXI export folder |
| `probe replay --dir <folder>` | Reads an existing export folder once (old exports and live messages are handled alike) |
| `probe check [--out <folder>] [--merge 5] [--grid]` | Lists the gaps and writes the resync lists |
| `probe status` | Messages, records, extracts and gaps as JSON (also `GET /status` on the listener) |
| `probe sql <businessdate\|future\|inhouse\|block\|blockcount>` | Prints a built-in query, to copy and adapt |
| `probe inspect [--title Resync] [--depth 12] [--max 3000]` | Look-only Access Bridge tree (Windows) |

## Safety rules built in

- **Session set-up.** `pms_p.initialize(<reports user>, <password>, <hotel ID>)` runs once on the
  session before the read-only transaction (the hotel's own set-up; it sets the hotel for the whole
  session). A failure stops the extract.
- **Read-only Oracle.** Every query must be one `SELECT` or `WITH` statement. Anything that could
  write (`INSERT`, `UPDATE`, `DELETE`, `MERGE`, DDL, `BEGIN`, `FOR UPDATE`, a second statement) is
  refused before it reaches the database. The queries run in a `SET TRANSACTION READ ONLY`
  transaction that is always rolled back, with a timeout (`PROBE_QUERY_TIMEOUT`) and a row limit
  (`PROBE_ROW_LIMIT`). A query that goes over the limit writes no CSV.
- **No guest columns.** Only the columns the tool reads are kept: stay, status, counts, codes,
  room, share and the block grid. Names, company, agent, group and payment columns are dropped and
  listed, even when a hotel's own SQL selects them.
- **Cards masked at receipt** (hard rule 2). `oxi.MaskXML` keeps the last 4 digits of every card
  number before anything is written to probe.db or to a bridge file. The clear body only lives in
  memory while it is parsed. It follows the parser's own rules: card elements always, ID elements
  never, Luhn runs in any other text. A test proves that every sample in `testdata/samples` parses
  the same after masking.
- **Nothing is lost.** The listener answers 200 only once the message is committed, and 500
  before that, so OXI resends it. A repeat (same property, transactionId and body) is counted, not
  stored twice. A message that does not parse is stored with its error.
- **No RESULT messages** are sent back to OXI (see the open questions).
- **The export folder is only read.** The watch moves, renames and deletes nothing there.
- **Listener access.** By default only loopback can post. `PROBE_ALLOW` lists the OXI server's
  addresses, and HTTPS is used when `PROBE_TLS_CERT` and `PROBE_TLS_KEY` are set.
- **Inspect is look-only.** It never types, clicks, sets a value or runs an action.

## probe.db

| Table | One row per |
| --- | --- |
| `oxi_message` | Message received: label values, kind, action, V5 ID, masked XML, parse error, repeats |
| `oxi_latest` | V5 record (reservation, block, profile): its newest full message and stay summary. Each embedded sharer of an in-house share message is its own record (same split as the tool, phase 18f). A `SHARE` action message never becomes the newest message (phase 18e) |
| `watched_file` | File of the export folder already read (path, size, time) |
| `extract_run` | Extract of one kind: business date, row count, CSV, error |
| `extract_reservation` | Reservation of a future or in-house run |
| `extract_block_night` | Block, room type and night of a block run (all kept columns in `row_json`) |
| `check_run`, `sync_gap` | Each check and its gaps |

The newest message of a record is the one with the highest OXI transactionId. On a tie, the
later arrival wins.

## Gaps

| Gap | Meaning | What to do |
| --- | --- | --- |
| `missing_in_oxi` | In the extract, no OXI message | Resync it (in the resync list) |
| `differs` | Arrival, departure, room type, rate code, block code or status differ | The message is older than the database. Wait for the next event or resync it (in the list) |
| `not_in_extract` | OXI message, not in the extract (both reservation extracts needed) | Usually cancelled, checked out or outside the window. Listed only |
| `grid_differs` | Block night differs (only with `--grid`) | Resync the block with pickup counts |
| `count_differs` | Active blocks in V5 (the hotel's Allotment count) differ from the OXI block records not cancelled and ending on or after the business date | Look at the block gaps; not in the resync list |

Reservations are matched on `CONFIRMATION_NO` = OXI `reservationID` (decisions.md 2026-11-24).
Numbers at most `--merge` apart share one From–To range, because resending a few extra
reservations is harmless (the newest message wins).

## Guesses to confirm (marked [Guess] in the code)

| Guess | Where | How to confirm |
| --- | --- | --- |
| `BUSINESSDATE` table, `STATE = 'OPEN'` | `businessdate.sql` | DESCRIBE on a V5 test schema, or the hotel's own query in `PROBE_QUERY_DIR` |
| The block date filter of the grid query | `block.sql` | The hotel's own grid SQL (the count query is the hotel's) |
| OXI block status CANCEL stands for the excluded V5 booking statuses | `gap.activeOXIBlocks` | One cancelled block in V5 and in its message |
| go-ora works with the hotels' Oracle version | `extract/oracle.go` | First run on a V5 test schema |
| Status pairing RESERVED = RESERVED, INHOUSE = CHECKED IN or DUE OUT, CANCELED = CANCELLED | `gap.statusPairs` | One known record of each |
| Block grid pairing TO_SELL = numberToBlock, SOLD = mfNumberSold | `gap.gridPairs`, so `--grid` is off by default | One block checked in V5 and in its message |
| Bridge file name `<property>.<kind>.<transactionId>.xml` | `capture.bridge` | Harmless: the tool reads any `.xml` and orders by label, then file name |
| Resync file layout (plain `FROM,TO`) | `resync_reservations.csv` | The team's DataLoad sheet |
| Access Bridge struct layout, the 64-bit handles of the -32/-64 DLLs, and the message pump | `inspect_windows.go` | Run `probe-inspect.exe` on a V5 test property |

## Open questions (from the design doc, still to be answered)

1. How does each hotel produce today's XML: OXI File System method, FTP, or something else? Which interface ID?
2. Is that interface subscribed to the reservation, block and profile business events, and can it stay on until cutover?
3. Can the hotels give a read-only Oracle user? (`pms_p.initialize` is needed: answered 2026-12-14.)
4. Is a V5 test property available to test the HTTP comm method and RESULT behaviour safely?
5. Should probe.db keep masked XML only (built so), or also a clear copy for `postCardNumbers`?
   Today it keeps masked only, so cards are posted from the token file.

## Decisions to record (draft for docs/decisions.md, after review)

- 2026-12-12: The probe is a separate binary (`go/cmd/probe`, `go/internal/probe/...`) in the
  same Go module. It reuses the OXI parser, masking and `v5extract`'s columns. oxi2ohip is not
  changed except for two additions to `internal/oxi` (`ParseBytes`, `MaskXML`) that the tool
  does not call. The Oracle driver is the pure-Go `github.com/sijms/go-ora/v2`.
- 2026-12-12: probe.db and bridge files hold masked XML only. No RESULT messages are sent to OXI
  in version 1.
- 2026-12-14 (recorded in docs/decisions.md): the hotel's own SQL and `pms_p.initialize` session
  set-up; in-house = `RESV_STATUS IN ('CHECKED IN', 'DUE OUT')`.
- 2026-12-12: The Oracle extract runs only single SELECT/WITH statements in a read-only
  transaction. Columns outside the allow-list (guest and payment data) are dropped.
