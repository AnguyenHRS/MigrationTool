# Child ages: fitting the V5 children to the OPERA Cloud child buckets

Status: amendment approved by the user on 2026-11-15; amended 2026-11-16 (user): the OPERA Cloud
buckets are loaded on the Connection screen, and a switch there allows amending the extract's
child ages (section "Connection screen"). Build-plan phases 26a (load the OPERA Cloud buckets),
26b (the ages, all three V5 shapes, and the switch) and 26c (UAT). 26a and 26b are built
(2026-11-16); since 26b, `childBucketAges` is one age per **V5** bucket, so loading new OPERA Cloud
buckets never makes it invalid. 26c (UAT, 2026-11-17) is done: see "UAT result (phase 26c)".

## Problem

OPERA V5 and OPERA Cloud both group children by age into "child buckets" (Age Qualifying Groups),
but each system has its own buckets, set up separately:

- **V5** puts each child into one of the hotel's V5 buckets. The extract carries the result.
- **OPERA Cloud** has its own buckets in OPERA Controls. It sorts each child of a reservation by
  the child's **age**, not by a bucket number.

When the two setups differ, a child can land in another bucket in OPERA Cloud, or in no bucket at
all. The original migration tool got **26 OHIP refusals "child age outside buckets"**
(docs/reverse-engineering-report.md, error class 9). The tool today sends the V5 ages unchecked
and assumes ages from a hand-typed bucket setting that is never compared with OPERA Cloud.

## What the V5 extract holds

Per rate (`RatePlan/Rates/Rate`), V5 exports:

| Field | Meaning |
| --- | --- |
| `mfChildren` | number of children |
| `mfChildren1` … `mfChildren5` | children per **V5** bucket 1–5 |
| `ReservationChildAges/ReservationChildAge/@childAge` | the real ages, when the hotel entered them (also under `ResGuest`) |

The extract does **not** say which ages each V5 bucket covers: that is V5 setup. V5 sorts by age,
since no age ever appears in two buckets of the same hotel. The ranges inferred from the samples:

| Hotel | V5 bucket 1 | V5 bucket 2 | Buckets 3–5 |
| --- | --- | --- | --- |
| KIBKK1 | 0–5 | 6–12 | never used |
| OGP | 0–8 | 9–11 | never used |

These are the lowest and highest ages seen, so a real V5 range can be wider (OGP bucket 2 may go
to 12). Each hotel should confirm its ranges.

### The three shapes

Reservations with children in the samples (`Newsamples/`, `testdata/samples/` and
`hotels/*/samples/`; each reservation counted once, however many folders hold a copy; the first
rate with children). Ages are taken from the rate, or from `ResGuest` when the rate has none,
as `realAges` does:

| Shape | What V5 exports | KIBKK1 | OGP | AJM | SB |
| --- | --- | --- | --- | --- | --- |
| 1 | the real ages, one per child | 201 | 103 | 0 | 0 |
| 2 | counts per V5 bucket, **no** ages | 1 | 11 | 8 | 0 |
| 3 | `mfChildren` only: no `mfChildren1..5` tags (KIBKK1), or all of them 0 (SB); no usable ages | 1 | 0 | 0 | 12 |

Notes on the counts:

- **KIBKK1 shape 1** has two kinds. In 173 reservations the ages and the bucket counts are on
  the rate. In 28 the rate has no `mfChildren1..5` tags and no ages, but `ResGuest` holds one age
  per child, so the real ages are sent (e.g. `Newsamples/ReservationB1/HRSSG.reservation.197806952.xml`:
  2 children, ages 8 and 10).
- **KIBKK1 shape 3** is `Newsamples/ReservationB1/HRSSG.reservation.197807137.xml`: 2 children, no
  bucket tags, one age on `ResGuest`. The age count differs from the children, so no age is sent
  (warning) and both children fall under rule 3.
- An earlier count (2026-11-15) read the rate only and found 35 KIBKK1 reservations in shape 3;
  most of them are the 28 with ages on `ResGuest`.

Examples:

- **Shape 1:** `Newsamples/NewReervation/HRSSG.reservation.197385011.xml`: 2 children in V5
  bucket 2, ages 6 and 9.
- **Shape 2:** `Newsamples/ReservationB1/HRSSG.reservation.197801259.xml`: 1 child in V5 bucket 1,
  no age.
- **Shape 3:** `Newsamples/Shares/Reservation/sb.reservation.54845.xml`: children counted, every
  bucket 0, no ages.

## What OPERA Cloud does

- **The reservation body** (`postReservation`, `guestCounts`) has `adults`, `children`,
  `childAges[].age` and an optional `childBuckets.bucket1Count` … `bucket5Count`
  (go/internal/ohip/spec/rsv.json, `guestCountsType`).
- **OPERA Cloud sorts each child into its own buckets by age.** An age outside every bucket is
  refused while the buckets are on.
- **Room prices don't move.** Migrated rates are sent with `fixedRate: true`, so the bucket a child
  lands in can't change the room amount. The buckets still drive acceptance, per-child package
  prices and statistics.
- **The bucket ranges are OPERA Controls**, readable with `getOperaSettings`
  (`GET /ent/config/v1/settings`, entcfg). The setting names are not in the spec or Oracle's
  sample; a read-only probe on HRSSG (phase 26a) finds them.

**The tool sends ages only, never `childBuckets` counts.** Counts would carry the V5 bucket
numbers into OPERA Cloud's buckets, which is the mismatch itself; the ages let OPERA Cloud sort
by its own ranges.

## Rules

1. **Shape 1, real ages** (their number equals the children): the real ages are sent.
2. **Shape 2, V5 bucket counts without ages:** each child counted in `mfChildren<n>` gets
   `childBucketAges[n]`, the age chosen for **V5** bucket n. The suggested value is the oldest age
   of that V5 bucket.
3. **Shape 3, children in no V5 bucket:** the children the bucket counts don't account for
   (`mfChildren` minus the sum of `mfChildren1..5`) get `childAgeNoBucket`, only while
   `amendChildAges` is on.
   - OPERA Cloud refuses a child without an age while its buckets are on (user, 2026-11-17,
     phase 26c). So when `childAgeNoBucket` is not set, or the switch is off, such a reservation
     is an **error in Check** while the buckets are loaded from OPERA Cloud and on, until the
     switch is on and `childAgeNoBucket` is set.
   - With the OPERA Cloud buckets off (`[]`) or not loaded, these children are sent without an
     age, with a warning, so the hotel can update them after go-live.
4. **While `amendChildAges` is on, every age sent, whatever the shape, is fitted to the OPERA
   Cloud buckets** (user, 2026-11-15: nearest bucket edge). While it is off, the ages are sent as
   the extract has them, and an age outside the loaded OPERA Cloud buckets is an **error reported
   in Check, before posting**, naming the age and the buckets (never a refusal from OHIP). The
   fitting:
   - inside a bucket: unchanged;
   - below the lowest bucket: the lowest bucket's minimum;
   - above the highest bucket: the highest bucket's maximum;
   - in a gap between two buckets: the nearer edge (a tie goes to the lower bucket's maximum);
   - every change is a warning naming the V5 age, e.g. `child age 12 is outside the OPERA Cloud
     child buckets (0–5, 6–11): sent as 11`;
   - no OPERA Cloud buckets known (off in OPERA Cloud, or not read): the ages are not changed.
5. **The hotel gets the list.** Every adjusted or assumed age (rules 2, 3 and 4) is a warning
   with one fixed mark. Step 6 Verify lists them apart as "Child ages adjusted or assumed", so they
   can be sent to the hotel for checking before arrival.

### Worked example: KIBKK1, with OPERA Cloud buckets `[0,5]` and `[6,11]`, `amendChildAges` on

| V5 reservation | Shape | Sent | Warning |
| --- | --- | --- | --- |
| 1 child in bucket 1, age 4 | 1 | 4 | none |
| 1 child in bucket 2, age 12 | 1 | 11 | age 12 outside the buckets, sent as 11 |
| 1 child in bucket 2, no age, `childBucketAges` `[5, 12]` | 2 | 11 | age assumed 12 for V5 bucket 2, sent as 11 |
| `mfChildren` 2, no bucket tags, `childAgeNoBucket` 8 | 3 | 8, 8 | 2 children in no V5 bucket, age 8 assumed |
| the same, `childAgeNoBucket` not set | 3 | not posted | error in Check: 2 children in no V5 bucket and without an age (phase 26c) |

The same reservations with `amendChildAges` **off**:

| V5 reservation | Shape | Result |
| --- | --- | --- |
| 1 child in bucket 1, age 4 | 1 | 4 sent |
| 1 child in bucket 2, age 12 | 1 | error in Check: age 12 is outside the OPERA Cloud child buckets (0–5, 6–11); not posted |
| 1 child in bucket 2, no age, `childBucketAges` `[5, 12]` | 2 | error in Check: assumed age 12 is outside the buckets; not posted |
| `mfChildren` 2, no bucket tags | 3 | error in Check: 2 children in no V5 bucket and without an age; not posted (`childAgeNoBucket` is not used while the switch is off) |

## Connection screen (user, 2026-11-16)

A "Child ages" section on the Connection screen (`go/frontend/src/next/steps/Connect.tsx`,
settings through `go/internal/ui/postings.go` like the Migration postings):

1. **Loaded and saved by themselves** (phase 26a; user, 2026-11-16: no Load button, no Save).
   The settings check Step 1 runs once connected reads the buckets with `getOperaSettings`
   (read-only); when the saved ones differ or were never loaded, it writes OPERA Cloud's into the
   hotel's `settings.json` as `childBuckets`, with `childBucketsLoaded` (date and time of the
   read). The section shows each bucket highlighted with the ages it includes, or off. A save the
   settings loader refuses (a settings file it no longer reads, e.g. a value typed by hand that
   is not allowed) writes nothing; the reason is shown, and Needs attention on Step 1 and Step 2 lists it. `settings check` on the
   command line only reports (`differs`, `notLoaded`), it never writes.
2. **Allow amending child ages from the extract** (switch `amendChildAges`, phase 26b, off by
   default). On: rules 3 and 4 apply, and the fields `childBucketAges` (one age per V5 bucket) and
   `childAgeNoBucket` show under the switch. Off: the extract's ages are sent unchanged, and an age
   outside the loaded buckets is an error before posting (rule 4). Unlike the card-number switch,
   it needs no day code: nothing leaves the hotel's data, and every amended age is listed in
   Verify.
3. The section shows the buckets in use and where they came from: "Loaded from OPERA Cloud on
   <date>", or "Not loaded: default buckets (0–9, 10–12, 13–15)". While the buckets are not loaded,
   the switch is greyed out: ages are never fitted to buckets OPERA Cloud did not give.

## Settings (settings.json, per hotel)

| Setting | Meaning | Default |
| --- | --- | --- |
| `childBuckets` | OPERA Cloud's buckets, `[[min,max], …]`; `[]` = buckets off in OPERA Cloud. Written by itself from OPERA Cloud when Step 1 connects (phase 26a); `settings check` reports when it differs from OPERA Cloud's | `[[0,9],[10,12],[13,15]]` (not loaded) |
| `childBucketsLoaded` | new: when the buckets were loaded from OPERA Cloud; empty = not loaded | empty |
| `amendChildAges` | new: allow amending the extract's child ages (rules 3 and 4); Connection screen switch | off |
| `childBucketAges` | the age sent for a child counted in **V5** bucket n without an age; 1–5 ages, each 0–17 | each `childBuckets` maximum (as today) |
| `childAgeNoBucket` | new: the age sent for a child in no V5 bucket, used only while `amendChildAges` is on; 0–17 | not set: such a child is sent without an age |

Per-hotel examples from the inferred V5 ranges: KIBKK1 `childBucketAges` `[5, 12]`, OGP `[8, 11]`.

## What the hotel must confirm

1. **Its OPERA Cloud child buckets:** active or not, and the age range of each bucket (or a
   screenshot of the OPERA Controls setup).
2. **Aligned ranges:** we recommend setting the OPERA Cloud buckets to cover every age used in V5,
   at least up to the V5 maximum child age. If the ranges match, no age is adjusted.
3. **The age per V5 bucket** for a child counted without an age (`childBucketAges`).
4. **The age for a child in no bucket** (`childAgeNoBucket`), or that the front office will
   update these reservations after the migration.
5. **Packages priced per child:** their buckets must match the new ranges.

## Test plan

- **Unit tests (phase 26b):**
  - `TestFitChildAge`: inside, below, above, gap, tie, no buckets;
  - `TestGuestCountsShapes`: both worked examples (switch on and off), plus partial bucket counts
    (sum below the total);
  - `TestChildAgeSettings`: the new settings validation (`amendChildAges`, `childAgeNoBucket`,
    `childBucketsLoaded`);
  - the switch: off = the extract's ages unchanged and an out-of-bucket age an error in Check; on
    = fitted; greyed out (refused by the binding) while the buckets are not loaded;
  - the Verify mark;
  - the goldens should not change (switch off by default, sample ages are 12 or less).
- **Read-only (phase 26a):** the `getOperaSettings` probe on HRSSG; the parse of its response
  fixture; Step 1's check saves HRSSG's buckets with `childBucketsLoaded` (buckets that match or
  could not be read write nothing) and the section shows them; `settings check` reports a
  difference.
- **UAT on HRSSG (phase 26c), one row each, after the user's "post":**
  - HRSSG's buckets (0–6, 7–12, 13–18) hold every age the tool can send (0–17), so no age is
    outside them. For row 1 the buckets are changed by hand in OPERA Controls for the test (user,
    2026-11-16), e.g. to 0–5, 6–11, and set back to 0–6, 7–12, 13–18 after; Step 1 reloads them
    each time;
  - a shape 1 copy with a child age outside the changed buckets (e.g. 12): first with the switch
    off (error in Check, nothing posted), then on: dry run, post, read back `childAges` (11),
    re-post sends nothing; optionally the same age posted unchanged, to record OPERA Cloud's own
    refusal;
  - a shape 3 copy without `childAgeNoBucket`, to learn whether OPERA Cloud accepts a child
    without an age, then the same copy with `childAgeNoBucket` set.

## Open points

- ~~**The OPERA Controls setting names and value format** for the child buckets~~ Answered by
  the phase 26a probe, see "Probe result (phase 26a)" below.
- ~~**Does OPERA Cloud accept a child without an age** while its buckets are on?~~ No (user,
  2026-11-17): an error in Check, see rule 3 and "UAT result (phase 26c)" below.
- **OPERA Cloud bucket ages above 17** (HRSSG: 13–18) are kept as loaded (user, 2026-11-16): 26b
  fits ages to the loaded buckets as they are; only `childBucketAges` and `childAgeNoBucket` stay 0–17.
- **The V5 ranges** are inferred from the ages seen; each hotel confirms its own.

## Probe result (phase 26a, 2026-11-16)

Read-only `getOperaSettings` on UAT HRSSG (`hotelId=HRSSG`), wildcards `CHILD`, `BUCKET`, `AGE`:

- The buckets are the function **`CHILD_RATES`** ("Child Rates By Defined Buckets", group Rate
  Management, level Hotel, `valueType` Yn). `N` = no child buckets.
- Its settings are **nested** under it (`settings[]` of the function, not top-level
  `appSettings`): `MIN_CHILD_AGE_BUCKET1..3` and `MAX_CHILD_AGE_BUCKET1..3`, `valueType`
  Integer, the value a string (`"6"`), both ends included. HRSSG: **0–6, 7–12, 13–18**.
- Rate buckets 4 and 5 have a label only (`CHILD4_LABEL`, `CHILD5_LABEL`, empty on HRSSG), no
  ages, so OPERA Cloud has at most 3 age buckets. Also nested: `FREE_CHILD_RATES` (Y).
- The wildcard matches the function and returns all its nested settings; `BUCKET` matches
  `CHILD_RATES` too (by its description), not the nested names, so the tool reads `CHILD`.
- Parsing (`go/internal/ohip/entcfg.go`): `N` = `[]`; a missing function, half a range, a value
  that is not a whole number, a hole (bucket 3 without bucket 2), min above max or an overlap is
  an error; buckets are never guessed. Response fixture (links removed):
  `go/internal/ohip/testdata/getOperaSettings-childBuckets.json`.

## UAT result (phase 26c, 2026-11-17)

UAT HRSSG, job store copy `runs/uat-26c` (from `runs/uat-24c`), scratch settings. The test copies
are reservation 7950066 (cloud 961191, its profiles already in OPERA Cloud) with children added:
1 adult, 2 children, 2027-12-25 for 3 nights, rate B-BAR. The KIBKK1 samples were not used: their
guest profiles need codes HRSSG does not map. HRSSG's buckets were changed by hand to 0–5, 6–11
(bucket 3 empty) for the test, saved into the settings as Step 1 does (`settings check`: `ok`), and
set back to 0–6, 7–12, 13–18 after.

| Row | V5 copy | Switch | Result |
| --- | --- | --- | --- |
| 1 | 7926001, ages 6 and 12 (V5 bucket 2) | off | error in Check: `child age 12 is outside the OPERA Cloud child buckets (0–5, 6–11): not posted`; 0 requests |
| 1 | the same | on | sent 6 and 11 (warning `… sent as 11`); created **983058** (POST 201); read back `childAges` [6, 11]; re-post sends nothing |
| 2 | 7926002, `mfChildren` 2, no bucket counts, no ages | off | error in Check: 2 children in no V5 bucket and without an age; 0 requests. Not posted: OPERA Cloud refuses a child without an age (user) |
| 2 | the same, `childAgeNoBucket` 8 | on | sent 8 and 8; created **983047** (POST 201); read back `childAges` [8, 8]; re-post sends nothing |

- OPERA Cloud sorted the children into its own buckets by age: both reservations read back with
  `childBuckets.bucket2Count` 2, although the tool sends ages only.
- The `[child age]` notes of both reservations are kept in the job store for Step 6 Verify.
- Both test reservations stay in OPERA Cloud UAT.
- Not done (user): posting age 12 unchanged to record OPERA Cloud's own refusal; the original
  tool's 26 refusals "child age outside buckets" already show it.

## Appendix: note to the hotel

> **Subject: Child ages in the OPERA Cloud migration – please confirm your child bucket setup**
>
> Dear [Hotel] team,
>
> During the migration of reservations from OPERA V5 to OPERA Cloud, we found that the two
> systems may group children by age differently. Please review the points below and confirm the
> items marked **Action**.
>
> **1. How the two systems group children**
>
> - **OPERA V5** sorts each child into an age group ("child bucket"), using the age ranges set up
>   in your V5 system. From your data, your V5 groups appear to be: Bucket 1: ages [0–5],
>   Bucket 2: ages [6–12].
> - **OPERA Cloud** has its own child buckets, set up in OPERA Controls. It sorts each child by
>   the child's age, not by the V5 bucket number.
>
> If the ranges differ, the same child can fall into a different group in OPERA Cloud, or into no
> group at all.
>
> **2. What this affects**
>
> - **Room rates:** no impact. Migrated reservations keep the exact V5 room amount.
> - **Packages priced per child, and statistics or reports by child age group:** these follow
>   OPERA Cloud's buckets.
> - **Reservations with a child outside every OPERA Cloud bucket:** OPERA Cloud may refuse them.
>   For example, a 12-year-old when the OPERA Cloud buckets end at age 11.
>
> **3. Reservations in your data**
>
> | Case | Count | What we will do |
> |---|---|---|
> | Child with an age recorded in V5 | [201] | Migrate the real age |
> | Child in a V5 bucket, but no age recorded | [1] | Use an agreed age for that bucket (see Action 3) |
> | Child counted, but no bucket and no age in V5 | [1] | Use an agreed default age (see Action 4) |
>
> If an age does not fit any OPERA Cloud bucket, and you agree that we amend ages, we will use the
> nearest age that fits (for example 12 becomes 11). Each such reservation will be listed in a
> report for your review. Without your agreement, these reservations are held back and listed
> for correction before they are migrated.
>
> **Actions for the hotel**
>
> 1. **Confirm your OPERA Cloud child buckets.** Please confirm that child buckets are active in
>    OPERA Cloud and give the age range of each bucket (or send a screenshot of the setup in
>    OPERA Controls).
> 2. **Align the ranges if possible.** We recommend setting the OPERA Cloud buckets to cover every
>    age used in V5, at least up to your V5 maximum child age of [12]. If the ranges already
>    match, nothing will be adjusted.
> 3. **Age to use when V5 has no age.** For a child counted in a V5 bucket without an age, which
>    age should we use? Our suggestion is the oldest age of the bucket: bucket 1 → [5],
>    bucket 2 → [12].
> 4. **Age for children with no bucket.** For children counted without any bucket or age, which
>    age should we use? Or should the front office update these reservations after the
>    migration?
> 5. **Packages per child.** If you have packages priced per child bucket, please check that
>    their buckets match the new ranges.
>
> After the migration we will send you the list of reservations whose child age was adjusted or
> assumed, so the front office can check them before arrival.
>
> Best regards,
> [Name]

Fill the bracketed values per hotel from the tables above (OGP: buckets 0–8 and 9–11, counts
103 / 11 / 0).

## Sources

- `go/internal/transform/reservation.go` (`guestCounts`, `realAges`, `fixedRate`)
- `go/internal/config/settings.go` (`childBuckets`, `childBucketAges`, `BucketAges`)
- `go/internal/ohip/spec/rsv.json` (`guestCountsType`, `childBucketsType`)
- `docs/ohip-specs/property/v1/entcfg.json` (`getOperaSettings`)
- `docs/decisions.md` 2026-10-08 (bucket ages) and 2026-10-27 (real ages, phase 17j)
- `docs/reverse-engineering-report.md` (error class 9, ChildBuckets)
- The samples in `Newsamples/`, `testdata/samples/` and `hotels/*/samples/`, counted 2026-11-15 and
  recounted 2026-11-16 (unique reservations, ages from the rate or `ResGuest`)
