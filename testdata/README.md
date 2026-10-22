# Test data

| Folder | Contents | Who writes it |
| --- | --- | --- |
| samples/profile, samples/reservation | OXI XML inputs, card numbers masked (last 4 kept) | `tools/export_golden.py` |
| legacy/profile, legacy/reservation | What the ORIGINAL tool posted for each sample (POST body, and last PUT for reservations). Contains its bugs | `tools/export_golden.py` |
| expected/profile, expected/reservation | Curated expected output of OUR tool: legacy output with the known bugs fixed, cloud IDs replaced by `{{profile:<v5 id>}}` placeholders | Created in phase 4/5, reviewed by the user |
| samples/block | OXI allotment XML from property OGP (`<block code>.xml`), card numbers masked (last 4 kept). No legacy output: the original tool never created blocks | Phase 8d, from `Newsamples/Blocks`, reviewed by the user |
| expected/block | Expected `postBlock` body of OUR tool per block sample (hotel OGP, profiles as `{{profile:<v5 id>}}`) | Phase 8d, reviewed by the user |

Rules:
- Never put a full card number here. `export_golden.py` masks them; tests also check.
- `expected/` files change only when the user approves. Implementation sessions treat this
  folder as read-only.
- Keep the repository private: samples still contain guest names unless exported with
  `--anonymize`.
