# Decisions

Record each decision once: date, decision, reason. Newest first.

| Date | Decision | Reason |
| --- | --- | --- |
| 2026-10-06 | Go is the primary implementation; Python is optional for cross-checking | Single exe for hotel servers, simple concurrency, readable code |
| 2026-10-06 | Keep the original mapping-file format | Existing project mappings load unchanged |
| 2026-10-06 | SQLite via modernc.org/sqlite (pure Go) | No C compiler needed on Windows |
| 2026-10-06 | Card numbers masked at load (last 4 kept) | Original tool stored full PANs in XML copies, DB and logs |
| 2026-10-06 | Create profiles in one POST (no create-then-PUT) | Original made about 9 calls per profile; 3 are enough |
| 2026-10-06 | UAT only until phase 8 passes | Safety |
