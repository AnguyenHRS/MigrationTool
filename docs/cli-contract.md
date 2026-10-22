# CLI contract

Every implementation (go/, python/) exposes these commands with the same arguments and the
same output, so `tools/compare.py` can diff them. JSON output: UTF-8, sorted keys, 2-space
indent, trailing newline. Exit code 0 = success, 1 = validation problems found, 2 = error.

| Command | Input | Output (stdout) |
| --- | --- | --- |
| `version` | — | `oxi2ohip <version> (<language>)` |
| `ping` | `.env` | JSON: `{ "tokenOk": true, "businessDate": "YYYY-MM-DD", "hotelId": "..." }` |
| `transform profile <file.xml>` | one OXI profile XML | OHIP CRM profile JSON (the create body) |
| `transform reservation <file.xml> [--update] [--routing]` | one OXI reservation XML | OHIP RSV create body JSON (`{"reservations": {"reservation": [ ... ]}}`), without routing; with `--routing`, the JSON list of routing requests sent after the create (one `{"criteria": {...}}` per payee + folio window, `[]` when there is none; the reservation is `"{{reservation:<v5 id>}}"`); with `--update`, the update body (standalone packages, block link). No export so far needs one: `--update` then prints nothing, says why on stderr and exits 0. Cloud profile IDs become `"{{profile:<v5 id>}}"` when no job store is given. Card numbers are always `"{{token:<reservationId>:<last4>}}"`: with a token file, a card without a token is left out (warning); the token itself is inserted only into the HTTP request when posting, never into printed or saved output |
| `transform block <file.xml>` | one OXI allotment XML (`allotment.fidelio.6.0`) | OHIP BLK create body JSON (`{"blocks": {"blockInfo": [{"block": {...}}]}}`): block details, profiles as `"{{profile:<v5 id>}}"`, owner and rate codes. With `--grid`: the `putBlockAllocation` body instead (allocation `INITIAL`, block ID `"{{block:<code>}}"`, allotted rooms and 1-4 person rates per room type and night; never the V5 pickup). Prints nothing (exit 1) when the block has no code or dates |
| `mapping check [--offline]` | mapping/ + cloud catalogue; `--offline` uses the `--catalogue` snapshot, or only the checks that need no catalogue when none is given | JSON list: `{ "file", "code", "problem" }` (duplicate, empty, target missing in cloud). Mapping files without a cloud list are named on stderr |
| `catalogue snapshot --out <dir>` | `.env` (read-only: GET and the token request only) | Writes one `<list>.json` per cloud list; prints `{ "coverage", "lists", "out" }` |
| `catalogue from-mapping --base <dir> --out <dir>` | mapping/ + a snapshot | Reference catalogue built from the mapping files' cloud codes (lists marked `"source": "mapping"`), other lists copied from the base snapshot; same summary as `snapshot` |
| `validate <folder> [--offline]` | OXI folder | JSON list: `{ "code", "entity", "field", "file", "problem", "severity", "srcId" }` (`code` = the V5 value that caused the problem and `srcId` = the V5 profile or reservation ID; both left out when empty, and `code` never holds a name, email or card value). `--offline` skips the block and availability checks |
| `post --dry-run <folder>` | OXI folder (searched recursively for `*.xml`) | Writes `<runs>/<yyyyMMdd-HHmmss>/requests/<seq>-<entity>-<v5 id>.json` (`{operation, method, path, body}`), `problems.json` and `summary.json`, where `<runs>` is the folder of `--store` (default `runs`); prints the summary JSON. Profiles are numbered before blocks (`postBlock`, then `putBlockAllocation` and `putBlockStatus`; the summary then has `blocks`), and blocks before reservations, which carry `"{{block:<code>}}"` until the block has a cloud ID; a block neither in the cloud nor in the run is left out of the reservation (warning: linked once the block is posted); the routing requests of a reservation (`putRoutingInstructions`, path and body with `{{reservation:<v5 id>}}`) follow its create; reservations whose profiles have no cloud ID and are not in the run are listed as waiting. Reads the job store if it exists, never changes it. Exit 1 when problems or waiting reservations were found |
| `post <folder>` | OXI folder | Posts in order (profiles with their AR accounts, then blocks, then reservations each followed by its routing, then post-phases); prints a summary JSON: `arAccounts`, `blocks` (`created`, `failed`, `invalid`, `matched`, `past`, `skipped`, `unfinished`, `waiting`; only when the folder has block files), `profiles` (`created`, `failed`, `fromReservations`, `invalid`, `matched`, `skipped`, `unfinished`), `reservations` (`created`, `failed`, `invalid`, `matched`, `skipped`, `unfinished`, `waiting`), `routing` (`created`, `existing`, `failed`, `unfinished`), `shares` (`created`, `existing`, `failed`, `invalid`, `unfinished`, `waiting`; only when `combineShares` is on), `checkIns` (`created`, `existing`, `failed`, `invalid`, `otherDate`, `unfinished`, `waiting`; only when `checkIn` is on), `problems`, `mode`, `out`, `run`. Without a token file reservations are posted without cards. Traces dated before the cloud business date are left out (warning; also in online `validate`), and blocks that end before it are not migrated (`past`). A reservation whose block has no cloud ID is posted without it and linked once the block is posted (`blockLinks`: `created`, `existing`, `failed`, `unfinished`, `waiting`; only when the store has block links); a block whose grid does not fit the house availability waits, and its reservations with it. Exit 1 when anything failed, is invalid, waits or is unfinished, or a share, block, block link or check-in failed, is invalid, waits or is unfinished |
| `report [--run <id> \| --all]` | job store (read-only) | JSON: `counts` (entity → step → status), `errorClasses` (`class`, `count`, `examples`; failed and unfinished jobs, class = operation + HTTP status + OPERA code, else the message with numbers blanked), `jobs`, `run`, `mode`, `started`, `finished`, the run's `summary`, `csv`. Default: the latest post run (the jobs it changed). `--all`: every job. Writes `report.csv` (`entity, srcId, step, status, dstId, attempt, errorClass, lastError, waitingOn, file, updatedAt`) into `runs/<id>/` (`runs/report-<time>/` with `--all`). Exit 1 when there is no store or no such run |

Global flags: `--env <path>` (default `.env`), `--mapping <dir>` (default `mapping`),
`--store <path>` (default `runs/store.db`), `--settings <path>` (default `settings.json`),
`--tokens <path>` (default `tokens.csv`), `--catalogue <dir>` (catalogue snapshot used when
offline; goldens use `testdata/catalogue`), `--verbose`.

Placeholders let `transform` work offline and keep golden files independent of the cloud IDs
issued in a particular environment.

## Token file
CSV from the payment provider, UTF-8, header row:
`reservationId,last4,expiry,token` (reservationId = V5 reservation id, expiry = `YYYY-MM`).
The card is matched on reservationId + last4. A card with no match is not posted and
`validate` reports it (severity `warning`). The file is gitignored and never logged.

## Settings file
Non-secret JSON (secrets stay in `.env`). Unknown keys are an error.

| Key | Type | Default | Effect |
| --- | --- | --- | --- |
| `checkIn` | bool | false | Post-phase: check in the in-house reservations whose arrival is the business date (others: warning), assigning the V5 room first when the cloud reservation has none |
| `combineShares` | bool | false | Post-phase: combine share pairs (`RoomStay/mfshareCode`) once both legs exist; the leg with a rate is the main one. The joining leg is created without a room number, and the combine puts it in the main leg's room |
| `cancellationSync` | bool | false | Post-phase: cancel cloud reservations cancelled in V5 |
| `useDefaultMappingValue` | bool | false | Allow a mapping file's `defaultValue` (rule 4) |
| `childBuckets` | list of `[min,max]` | `[[0,9],[10,12],[13,15]]` | Child-age buckets |
| `childBucketAges` | list of int | each bucket's max (`[9,12,15]`) | Age sent in `childAges` for each child counted in V5 `mfChildren<n>` (bucket n). One age per bucket; each must lie inside its bucket |
| `pseudoRoomTypes` | list of string | `[]` | Room types flagged `pseudoRoom` |
| `defaultRatePlanCode` | string | none | Used when the XML rate code is empty; must exist in the cloud |
| `defaultPaymentMethod` | string | none | Cloud payment method for reservations without one in V5 (warning); must not be empty |
| `udfStampPrefix` | string | hotel ID | Prefix of the UDFC14/UDFC15 stamps (`<prefix>-<id>`) |
| `lastNameAllCapitals` | bool | false | Upper-case surnames |
| `skipSystemComments` | bool | true | Drop SYSTEM comments |
| `arrivalDepartureToLocalTime` | bool | false | Convert arrival/departure times to hotel local time |
| `hotelTimeZone` | string | none (the machine's time zone) | Hotel time zone (IANA name, e.g. `Asia/Bangkok`) used to read V5 timestamps, which carry no offset (e.g. `createDateTime`) |
| `workers` | int, 1–16 | 4 | Files processed at the same time in `post` (profiles, then reservations). Use 1 for careful first runs; the output does not depend on it |
