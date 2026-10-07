# CLI contract

Every implementation (go/, python/) exposes these commands with the same arguments and the
same output, so `tools/compare.py` can diff them. JSON output: UTF-8, sorted keys, 2-space
indent, trailing newline. Exit code 0 = success, 1 = validation problems found, 2 = error.

| Command | Input | Output (stdout) |
| --- | --- | --- |
| `version` | — | `oxi2ohip <version> (<language>)` |
| `ping` | `.env` | JSON: `{ "tokenOk": true, "businessDate": "YYYY-MM-DD", "hotelId": "..." }` |
| `transform profile <file.xml>` | one OXI profile XML | OHIP CRM profile JSON (the create body) |
| `transform reservation <file.xml>` | one OXI reservation XML | OHIP RSV create body JSON (`reservations.reservation[0]`), with cloud profile IDs replaced by `"{{profile:<v5 id>}}"` placeholders when no job store is given |
| `mapping check` | mapping/ + cloud catalogue (or `--offline`) | JSON list: `{ "file", "code", "problem" }` (unmapped, duplicate, target missing in cloud) |
| `validate <folder>` | OXI folder | JSON list: `{ "file", "entity", "field", "problem", "severity" }` |
| `post --dry-run <folder>` | OXI folder | Writes `runs/<timestamp>/requests/*.json`; prints a summary JSON |
| `post <folder>` | OXI folder | Posts in order (profiles, then reservations, then post-phases); prints a summary JSON |
| `report [--run <id>]` | job store | JSON summary + `runs/<id>/report.csv` |

Global flags: `--env <path>` (default `.env`), `--mapping <dir>` (default `mapping`),
`--store <path>` (default `runs/store.db`), `--verbose`.

Placeholders let `transform` work offline and keep golden files independent of the cloud IDs
issued in a particular environment.
