# ravr_closed (synthetic)

Hand-written RAVR events, not from an export: the samples in testdata/samples/restriction hold
only CLEAR_ALL and S_OPEN, so these cover closings until a real export arrives (phase 14c).
Shape copied from the EH samples; `days` is 0 because its meaning is not confirmed. Rate AAC is
in the reference catalogue (same-code rule). Replayed with business date 2027-01-01;
`expected.json` is the result.

| Label | Event | Effect |
| --- | --- | --- |
| 900 | CLOSED rate AAC 2027-03-01, 3 days | 03-02 cancelled by 902: two bodies |
| 901 | A_CLOSE house 2027-03-01, 2 days | 03-01 cleared by 904: 03-02 left |
| 902 | OPEN rate AAC 2027-03-02 | cancels 900 on 03-02 |
| 903 | CLOSED block GRP1 2027-03-10, 2 days | block restriction, `{{block:GRP1}}` |
| 904 | CLEAR_ALL house 2027-03-01 | cancels 901 on 03-01 (not 900: another rate) |
| 905 | CLOSED house 2026-12-30, 3 days | cut to the business date: 2027-01-01 only |
