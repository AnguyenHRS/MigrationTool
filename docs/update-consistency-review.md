# Update consistency review: profiles, reservations and blocks across migration batches

Status: **findings and solution design only. No fix is built yet.** Written 2026-12-06 on
branch `phase-18a-share-columns` (last phase 58c). The fix phases are rows 59a-59h of
docs/build-plan.md (`[ ]`); the user starts each one later, one at a time. The decisions of
section 7 are open until the user answers them; each answer goes into docs/decisions.md.

---

## 1. Context

A migration is not one post. The hotel loads OPERA Cloud from a first V5 export, then posts
newer exports (deltas) until cutover. A record already in OPERA Cloud whose export changed is sent
as an update (`updateChangedRecords`, phase 19), or set aside to `UPDATE` when the switch is off;
refused updates go to `Failed_update`; failed files can be posted again (phase 35c).

The user asked for a careful review of logic bugs that leave OPERA Cloud **inconsistent with V5**
in this multi-batch flow, for **profiles, reservations and blocks**.

### What was read

`go/internal/orchestrator`: `update.go`, `changed.go`, `messages.go`, `reservation.go`,
`reservation_update.go`, `block.go`, `block_update.go`, `blocklink.go`, `cancel.go`, `post.go`
(profile path, `splitCancelled`), `keywords.go`, `preferences.go`, `fixedcharge.go`.
`go/internal/store`: `store.go` (`Enqueue`, `Requeue`), `schema.go`, `resolve.go`, `legacy.go`.
`go/internal/oxi/parse.go`. `go/internal/transform`: `reservation_update.go`,
`profile_update.go`, `profile_note_add.go`, `reservation.go`, `block.go`, `block_update.go`,
`block_status.go`. `go/internal/monitor/monitor.go` (what Reservation tracking compares).
The OXI header line of one UAT export file per kind (PDXSIN-UAT, read-only).

### How to read the findings

- **Confirmed** = read in the code at the place named (file:line on the current branch).
- **[sample]** = needs a V5 export to confirm what V5 sends.
- **[OPERA]** = OPERA Cloud behaviour not proven; the user decides (CLAUDE.md working style).
- Severity: **High** = wrong inventory, revenue or guest data in OPERA Cloud with no error;
  **Medium** = blocked or delayed with a visible error; **Low** = noise that leads to mistakes.

### Not repeated here

Already in `docs/consistency-audit-findings.md` and `docs/migration-risk-review-findings.md`:
files in `UPDATE` never re-read (C5), in-house changes not sent (F-01/F-02), a matched profile
gets no V5 data (B4), an embedded profile copy is never updated (B5), the block code as the only
key (D1), block length changes not applied (by decision 2026-11-03).

---

## 2. Summary

| ID | Finding | Records | Severity | State | Fix phase | Needs |
|---|---|---|---|---|---|---|
| U1 | An older export overwrites a newer one across runs | Reservation, profile, block (also rate, package) | High | Confirmed | A2 | Decision Q1 |
| U2 | In one run the oldest message of a profile or block is posted, the newest rejected | Profile, block | High | Confirmed | A1 | Decision Q6 |
| U3 | A reservation update loses its block link, or a stale link job links it to the old block | Reservation, block | High | Confirmed | A3 | UAT 1 row |
| U4 | Keywords, preferences, negotiated rates, commission and profile routing never re-synced; the run says "updated" | Profile | High | Confirmed | A4 | Decision Q4 (AR) |
| U5 | A block cancelled / lost / refused in V5 after the first load stays active in OPERA Cloud | Block | High | Confirmed | B2 | Decision Q3, [OPERA] |
| U6 | Cancel and reinstate not ordered: a reinstated reservation ends cancelled in OPERA Cloud | Reservation | High | Confirmed in code, [sample] | B1 | Decision Q2, V5 sample |
| U7 | An update that needs a profile not in OPERA Cloud fails (Failed_update) instead of waiting | Reservation | Medium | Confirmed | A5 | — |
| L1 | Update = No sets aside a file whose version is already in OPERA Cloud | All | Low | Confirmed | A2 | — |
| L2 | A record found by PMSID / block code is taken as up to date without comparing | Reservation, block | Medium | Confirmed | B3 | Decision Q5 |
| L3 | An AR number changed in V5 after the first post is neither created nor reported | Profile (AR) | Low | Confirmed | A4 | Decision Q4 |

---

## 3. Findings in detail

### U1. An older export overwrites a newer one across runs (High)

**What happens.** Whether a record already in OPERA Cloud is updated is decided only by hashes:
the file hash against the create job's file hash, then the transformed body against the version
recorded as sent (`orchestrator/update.go:101-170`). The store keeps no OXI label and no V5
update time of the version in OPERA Cloud (`store/schema.go`, `store/store.go:425-449`). The
reservation's OXI label is read (`oxi/parse.go:161`) but used only to choose between messages
**inside one run** (`orchestrator/messages.go:38-43`). Profiles and blocks have no label at all
(see U2).

**Example.**
1. Batch 1: reservation R created from file F1 (label 100).
2. Batch 2 with Update changed records = No: F2 (label 200, new dates) is set aside to `UPDATE`.
   The warning tells the user to "post it in a later batch with Update changed records = Yes"
   (`changed.go:79`).
3. Batch 3 with the switch = Yes: F3 (label 300, newer dates and rate) updates R to version 3.
4. The user now posts the `UPDATE` folder as told. F2's body differs from version 3, so the full
   `putReservation` of **version 2** is sent: OPERA Cloud goes back to the batch-2 dates and rate.

The same happens with a file moved back from `Failed` (Post failed files again, 35c) or from
`Failed_update` after a newer export of the same record was posted, and for profiles
(`putProfile`) and blocks (`putBlock`, shift, grid, status).

**Effect.** Older dates, rates, room type, guest data or block dates in OPERA Cloud, with the
outcome "updated" and no error.

**How to see it today.** Reservation tracking with a fresh V5 extract shows the reservation's
arrival, departure, room type, block, status or rate code different from V5 (`monitor.go`
compares exactly these). Nothing shows it for profiles.

**Solution (phase A2).**
1. Store: a schema migration adds `label INTEGER NOT NULL DEFAULT 0` to `jobs`; `Job.Label`.
   The create (`DoneSeed`, with its seeded `StepUpdate` version) and each update (`Requeue` /
   `Done` of `StepUpdate`) record the OXI label of the export they sent. A store of an older
   version reads label 0.
2. `change` gets `label int64`; callers pass it: reservations (`res.Label`), profiles and blocks
   (after A1), rates and packages (`Label` already parsed).
3. `updateChanged`, first thing when the file changed (and in the re-send path): when both the
   export's label and the stored label are known and the export's is **lower**, nothing is sent.
   Warning: "export (OXI label X) is older than the version in OPERA Cloud (label Y); not sent".
   New outcome `outOlder`, counted with superseded; the file is sorted as decided in Q1.
   Label 0 on either side = today's behaviour (hashes only). Equal labels = today's behaviour.
4. `changedFiles` (Update = No, L1): a file is set aside only when its label is higher than the
   stored label (or, labels unknown, when its hash differs as today).
5. The dry run (`planReservationUpdate`, `planBlockUpdate`, profile, rate, package plans) says
   the same "older, not sent".

**Acceptance.** Unit tests with the fake cloud: lower label → no call, warning, outcome; higher
label → update sent and label stored; label 0 → as today; store migration from the current
schema keeps every job; `go test ./...`; goldens unchanged. No new OHIP operation, no UAT post.

---

### U2. In one run the oldest message of a profile or block is posted (High)

**What happens.** Profile and block files carry an OXI label like reservations
(`<?Label PDXSIN|PROFILE|28124212|SUCCESS?>`, `<?Label PSMCQ|ALLOTMENT|27957226|SUCCESS?>`), but
the parser does not read it (`oxi/parse.go:148-154` Profile, `:163-169` Block). When a run holds
two files of one V5 profile ID or block code, the **first file by name** is kept and the others
are ignored with an **error** (`orchestrator/plan.go:568-571`, `:577-581`; validate:
`preflight/offline.go:105`). Files are sorted by name (`post.go:291`, `plan.go:189`), and the
name carries the label (`pdxsin.profile.28124212.xml`): with one prefix and the same number of
digits, the first file is the **lowest label, the oldest message**.

**Example.** The folder holds `pdxsin.profile.28124212.xml` (old address) and
`pdxsin.profile.28130077.xml` (new address) of V5 profile 12345. The old address is posted; the
new file goes to Failed with "same V5 profile ID as …; this file is ignored".

**Effect.** OPERA Cloud gets the older profile or block. Combined with U1, posting the newer file
later is correct only by luck.

**Solution (phase A1).**
1. `oxi.Profile` and `oxi.Block` get `Label int64 \`xml:"-"\``, set by `oxiLabel(data)` in
   `parseBytes`, as for reservations, rates and packages.
2. `collectSourcesSkipping` (`plan.go`) and the validate loop (`preflight/offline.go`) keep, per
   V5 profile ID and per block code, the newest message: highest label, then the later file name
   (the rule of `latestReservations`). The others are **superseded**: a warning (not an error),
   listed on `profileSource.superseded` / `blockSource.superseded`, and they follow the kept
   file's outcome (`outcomes.follow`, as `post.go:769-771` does for reservations).
   `changedFiles` passes the superseded files for profiles and blocks too.
3. Profiles inside reservation or block files are unchanged (the export copy wins).

**Acceptance.** Tests: two profile files, one V5 ID → the higher label posted, the other
superseded and sorted with it; same for blocks; post, dry run and validate pick the same file;
goldens unchanged. No OHIP change, no UAT post.

---

### U3. A reservation update loses its block link, or links it to the old block (High)

**What happens.**
- The update path builds the body with `p.build()` and **discards** the list of blocks that are
  not ready (`reservation.go:563`, `:577`: `body, ps, _ := p.build(ctx, st)`).
- A block that is not ready (not in the cloud, or its grid or status job not done,
  `block.go:136-147`) gives an empty block ID (`blocklink.go:45-55`), and the transform then
  leaves `reservationBlock` out of the room rates (`transform/reservation.go:236-258`). The
  update's room stay replaces the cloud's, so the reservation **leaves its block**.
- No block link job is recorded on the update path; only the create path records one
  (`reservation.go:471`, `enqueueBlockLink`).
- A link job that already exists keeps the block code of the export it was made from:
  `linkBlock` reads the code from the job (`blocklink.go:152`) and never looks at the newer
  export. `reservation.go:370-376` even re-opens a failed link with the **old** code
  (`code, _, _ := strings.Cut(l.FileHash, "|")`).

**Examples.**
1. R is in block A in OPERA Cloud. V5 moves R to block B, whose export is not in the batch (or
   whose grid waits for availability). The update takes R out of A, and nothing ever links it to
   B.
2. R was created without block A (A not ready), so a link job to A waits. V5 then moves R to B, or
   out of any block. The update sends R without a block (warning "updated without its block"),
   and when A becomes ready the link step **links R to A**.

**Effect.** Pickup on the wrong block or none, block reservations missing from their group,
availability balance off, group billing and rooming lists wrong.

**How to see it today.** Reservation tracking compares the Block field; Availability balance
lists blocks whose pickup differs; Open steps lists open Block link rows (with the old code).

**Solution (phase A3).** The link job always follows the newest export, decided inside the
update just before its first PUT (so a crash cannot leave the reservation out of its block with
no job, the rule of the create path):
- V5 block C, ready: the PUT carries C. An open link job for another code is **closed as not
  needed** (new store mark, done-like: not an open step, not counted in Open steps or
  `neededSteps`); an open job for C is left (the link step then finds R in C).
- V5 block C, not ready: the link job is set to `C|hash` with `Requeue` (a done job too, since
  the PUT takes R out of its block) and waits on `block:C`; warning "updated without block C:
  linked once C is in OPERA Cloud".
- V5 without a block: an open link job is closed as not needed, with a warning.
- The failed-link retry on a changed export (`reservation.go:370-376`) takes the code from the
  export, and closes the job when V5 has no block any more.
- `linkBlock` closes (does not send) a link whose reservation is Cancelled in OPERA Cloud.
- The dry run (`planReservationUpdate`) lists the same.

**Acceptance.** Tests with the fake cloud for each case above (moved to a not-ready block; moved
to a ready block with an open old link; block removed in V5; failed link retried with the export's
code; cancelled reservation not linked); dry run equal to post; `go test ./...`. UAT: one row on
HRSSG-UAT (reservation in a block, newer export moves it to another block), dry run first, posted
only after the user's "post".

---

### U4. Profile sub-steps are never re-synced after the first post (High)

**What happens.** Keywords, preferences, negotiated rates, commission account and profile routing
are posted by their own steps, each through `Enqueue` (`keywords.go:24`, `preferences.go:25`,
`negotiated.go:73`, `commission.go:25`, `profilerouting.go:23`), and `Enqueue` keeps a **done
job done whatever the new file hash** (`store/store.go:400-413`). The profile update leaves these
out on purpose ("own steps", `transform/profile_update.go:31-33`). Reservations have `resync`,
which re-opens their routing and fixed charges after an update
(`reservation_update.go:178-187`); profiles have nothing like it.

The profile version is the hash of the whole body, keywords and preferences included
(`transform/profile_note_add.go:68-88`). So a change in keywords alone sends a `putProfile`
**without** the keyword, records the version as done, and the run reports "updated".

**Example.** First load: guest 12345 with preference "Non smoking". Later V5 adds "Feather-free
pillow" and a negotiated rate. The next batch updates the profile (outcome "updated"); OPERA
Cloud never gets the new preference or the negotiated rate, and no later run sends them.

**Effect.** Guest preferences (allergies, room requests), keywords, negotiated rates, profile
routing and commission codes missing in OPERA Cloud with no warning.

**Solution (phase A4).** After the create/update decision of a profile from its own file, when its
export changed and it is not set aside (`outChanged`) and its update did not fail, every sub-step
job that exists and is done with another file hash is re-opened with `Requeue` (a new
`profileResync`, the same pattern as `resync`). The steps already read OPERA Cloud first (the
profile is not "clean") and add only what is missing, so a repeat never doubles a value. A value
V5 no longer has stays a warning (no delete, as for notes and preferences today).
**User 2026-12-06: delete before adding.** The re-opened steps delete the values V5 no longer has,
then add the missing ones (open points in docs/decisions.md 2026-12-06).
L3: the AR account job is per profile (`post.go:1399`); an AR number that changed in V5 gives a
warning naming both numbers and the Create AR accounts tab (decision Q4).

**Acceptance.** Tests: a keyword / preference / negotiated rate added in a later export is sent
once; an unchanged export makes no call; a set-aside profile runs no sub-step; an AR number change
warns. `go test ./...`. UAT optional: one profile on HRSSG-UAT after the user's "post" (the
keyword and preference calls are verified already).

---

### U5. A block cancelled, lost or refused in V5 after the first load stays active (High) [OPERA]

**What happens.** A block whose V5 status maps to a Cancel, Lost or Refused status type gets no
body from the transform (`transform/block.go:382-385`), so a block already in OPERA Cloud has no
new version (`block_update.go:20-33`) and the post reports "the new version is invalid or ended,
not updated" (`block.go:194-201`, outcome Invalid). Its reservations keep their link
(`block.go:81-84`).

**Effect.** OPERA Cloud keeps the block's grid, deducting house inventory V5 has released; the
block stays bookable; availability and group reports differ from V5.

**Solution (phase B2, decision Q3).**
- Option 1 (suggested first, no new OPERA behaviour): a block done in the store whose newest V5
  status is Cancel / Lost / Refused gets an error and an open step "Block cancel" (job failed with
  "cancelled in V5 (status X): cancel or release block N in OPERA Cloud by hand, then post
  again"), the file stays Pending, the Verify gate blocks; the check reads the cloud status first
  and closes the step when the block is already cancelled there.
- Option 2 (later, after a UAT test on HRSSG-UAT): send the status path to the mapped cloud status
  (`putBlockStatus` hops, phase 28a). Unproven: a cancellation reason, a block with pickup, and
  what OPERA does with the grid.

---

### U6. Cancel and reinstate are not ordered (High) [sample] [OPERA]

**What happens.**
- In one run: every cancelled message is kept apart (`messages.go:28`), and `splitCancelled`
  (`post.go:788-837`) creates or updates the reservation from its reserved message, then the
  cancel post-phase cancels it from the cancelled message. **Labels are not compared.** If V5
  cancelled R (label 20) and reinstated it (label 30), R ends cancelled in OPERA Cloud while it is
  active in V5.
- Across runs: R cancelled by an earlier run; a newer export has R active again. The update gate
  refuses a Cancelled reservation (`reservation_update.go:49-51`,
  `transform/reservation_update.go:265-271`), so the file goes to `UPDATE` with a warning. It is
  no open step, and nothing reinstates R.

**Effect.** An active V5 booking is cancelled in OPERA Cloud: the room is sold to someone else,
the guest arrives with no reservation.

**How to see it today.** Reservation tracking with a fresh V5 extract shows the Status
difference; the post shows the warning "status in OPERA Cloud is Cancelled; only a reservation
before arrival is updated".

**Solution (phase B1, decision Q2, V5 sample first).**
1. Cancel only when the cancelled message is newer than the newest non-cancelled message of the
   reservation: in the run (labels), and against the label stored by A2. Otherwise a warning
   "cancelled in V5 (label X) and active again (label Y): not cancelled".
2. A reservation Cancelled in OPERA Cloud whose newest V5 message is active: an error and an open
   step "Reinstate" that blocks Verify ("reinstate in OPERA Cloud by hand, then post again").
   Sending a reinstate needs a new OHIP operation in `docs/ohip-operations.md` and a working
   request (user decision, `/ohip-op` first).
3. Needs a V5 export of a reservation cancelled and then reinstated: does V5 send a new reserved
   message with a higher label, and with which `mfReservationAction`?

---

### U7. An update that needs a new profile fails instead of waiting (Medium)

**What happens.** The create waits for profiles without a cloud ID (`reservation.go:396-407`,
`missingProfiles`); the update path does not check. `profileID` leaves `{{profile:<V5 ID>}}` in
the body (`plan.go:1109-1118`), the update refuses it as a read-back error
(`reservation_update.go:89-91`), which is a definite failure (`update.go:247-250`,
`outUpdateFailed`): the file goes to `Failed_update`, a folder no command reads (decisions
2026-11-24).

**When.** V5 attaches a new guest, company, agent or contact to a reservation already in OPERA
Cloud. With `createProfileFromReservationXML` off (the default since 2026-11-26) the copy inside
the reservation file is never created; only the profile's own export creates it.

**Effect.** The whole update (dates, rate, room type) is blocked, and its routing and fixed
charges wait behind it (`reservation.go:130-135`).

**Solution (phase A5).** In `changed()`, before building the update, missing profiles make the
update job wait on them (`Requeue` then `Wait`, as the create does), with the Pending issue
"update waits for profile(s) without a cloud ID: …"; outcome Waiting, file Pending. The next run
sends the update once the profiles are done. The dry run counts it as waiting.

**Acceptance.** Tests: new profile not in the cloud → update Waiting, no call, file Pending;
profile done in a later run → update sent; `go test ./...`. UAT optional on HRSSG-UAT.

---

### L1. Update = No sets aside a version already in OPERA Cloud (Low)

`changed.go:39` compares the file with the **create** job's hash, which never moves after an
update. A file whose version was already sent by an update (same body, or the same file still in
the folder) is set aside to `UPDATE` unvalidated, with the advice to post it later; that is how
old files get posted after newer ones (U1). Fixed in A2 (compare with the stored label, then the
version).

### L2. A match is taken as up to date (Medium, new store / second PC / old tool's records)

A reservation found by PMSID on the first try (`reservation.go:712-727`) or a block found by its
code (`block.go:345-361`) is recorded with this export's file hash and no version, without
comparing it with OPERA Cloud. If the cloud copy is older, this export is never sent; only a later
change in V5 updates it. Solution (phase B3, decision Q5): on a match with
`updateChangedRecords` on, run the update in the same job (read, compare, send when different,
record the version), as profiles already do with `matchUpdate` (phase 48).

### L3. AR number changed in V5 (Low)

See U4. A warning; creation only through the Create AR accounts tab (decision Q4).

---

## 4. Order and dependencies of the fixes

1. **A1** (U2) first: small, no store change, and A2 needs the profile and block labels.
2. **A2** (U1, L1): store migration; the guard every later phase relies on.
3. **A3** (U3): block link follows the export.
4. **A4** (U4, L3): profile sub-steps re-synced.
5. **A5** (U7): update waits for its profiles.
6. **B1, B2, B3** after the user's decisions (and the V5 sample for B1).

Each phase: plan → user's go → build → acceptance checks → summary and suggested commit message →
the user marks it. Reused code: `latestReservations` (`messages.go`) for A1; `resync` and
`resyncKeys` for A4; `enqueueBlockLink`, `Requeue`, `Wait` for A3 and A5; `missingProfiles` for
A5; `matchUpdate` for B3; the fake cloud of `orchestrator/*_fake_test.go` for every test.

---

## 5. Build-plan rows (in docs/build-plan.md as `[ ]`)

Phase A1 = 59a, A2 = 59b, A3 = 59c, A4 = 59d, A5 = 59e, B1 = 59f, B2 = 59g, B3 = 59h.

| Phase | What | Acceptance | Status |
|---|---|---|---|
| 59a | Newest message of a profile or block in a run (update consistency review U2): `oxi.Profile` and `oxi.Block` read the OXI label; post, dry run and validate keep the highest label (then the later file name) per V5 profile ID and block code; the others are superseded (warning, follow the kept file), no longer an error | Tests two profile files / two block files of one ID; post, dry run, validate agree; goldens unchanged; no UAT | [ ] |
| 59b | Never send an older export over a newer one (U1, L1): store migration `jobs.label`; create and update record the OXI label sent; an export with a lower label is not sent (warning, file outcome per decision); Update = No sets a file aside only when it is newer than the version in OPERA Cloud | Tests lower / higher / unknown label for reservation, profile, block, rate, package; store migration test; dry run says it; no UAT | [ ] |
| 59c | Block link follows the newest export (U3): on an update the link job is retargeted to the V5 block that is not ready, closed when V5 has another ready block or none; the failed-link retry takes the export's code; no link to a cancelled reservation | Tests of each case; dry run equal to post; UAT 1 row on HRSSG-UAT after the user's "post" | [ ] |
| 59d | Profile sub-steps re-synced on a changed export (U4, L3): keywords, preferences, negotiated rates, commission, profile routing re-opened (read first, add missing only); a changed AR number is a warning | Tests added value sent once, unchanged no call, set-aside no step, AR warning; UAT optional | [ ] |
| 59e | A reservation update waits for profiles not in OPERA Cloud (U7): update job Waiting, file Pending, sent on the next run | Tests; dry run counts it waiting; UAT optional | [ ] |
| 59f | Cancel and reinstate ordered (U6): cancel only when newer than the active message; a cloud-cancelled reservation active in V5 is an open step "Reinstate" | After decision Q2 and a V5 sample; tests; UAT 1 row on HRSSG-UAT | [ ] |
| 59g | Block cancelled in V5 after the load (U5): open step "Block cancel" (option 1) or status path (option 2) | After decision Q3; tests; UAT only for option 2 | [ ] |
| 59h | Update on a PMSID / block code match (L2) | After decision Q5; tests | [ ] |

---

## 6. User procedure for a multi-batch migration (prevents the issues until the fixes exist)

The rules below are for the hotel team and the migration consultant. Each says which finding it
prevents. Section 6.8 says which rules can be dropped once a phase is built.

### 6.1 Once per hotel, before the first load

1. **Decide `Update changed records` = Yes for every delta batch** (Post screen). With No, files
   pile up in `UPDATE` and must be posted before the next batch (U1, L1).
2. **Keep a batch log** (one line per batch): export date and time from V5, the lowest and highest
   OXI label in the file names (`<hotel>.<kind>.<label>.xml`), post date and time, who posted.
   The label in the file name is what tells old from new (U1, U2).
3. **Each batch holds the profile export, then the block export, then the reservation export**
   taken at the same time from V5. The tool posts profiles, blocks, reservations in that order
   within one post (U3, U7).
4. **Turn on `cancellationSync`** so V5 cancellations reach OPERA Cloud (U6).
5. **Avoid reinstating cancelled reservations and cancelling blocks in V5 during the migration
   window.** When it must happen, write the V5 number down in the batch log (U5, U6).

### 6.2 Preparing a batch folder

1. **Empty the leftovers first.** Before copying a new batch into the export folder, the folder and
   its `Pending`, `UPDATE`, `Failed`, `Failed_update` subfolders must hold no file of an earlier
   batch that you still intend to post. Post them now (oldest batch first), or archive them
   outside the folder. **Never post a file of an older batch after a newer batch was posted**: if
   its change is still needed, export that record again from V5 (it gets a new, higher label)
   (U1, L1).
2. **One batch at a time.** Never copy two batches into the folder together (U2).
3. **Same profile or block twice in one batch (U2).** Run Step 2 Check. An error "same V5 profile
   ID as `<file A>`; this file is ignored" (or "same V5 block code as …") names two files of one
   record: file A (kept and posted) and the file the error is on (ignored). Compare the numbers in
   the two file names (the OXI label): the file with the **lower** number is the older message.
   With one hotel prefix it is usually file A, i.e. the tool would post the older one. Move the
   lower-numbered file out of the folder (archive it), then run Check again.

### 6.3 Check and Review before the post

1. Step 2 Check: no errors left that you have not understood.
2. Step 4 Review (dry run), Show warnings, and look for these texts:
   - "block X is not in the cloud nor in this export" on a reservation already in OPERA Cloud:
     its update will take it out of its block (U3). Add the block's export to the batch, or post
     the block first and make sure its grid is not waiting for availability ("the house lacks
     rooms for the grid"), then post the reservations.
   - "updated without its block" on a reservation: check in V5 that the reservation is still in
     the block named in Open steps (U3).
   - A reservation with both a cancelled message and a reserved message in the batch: compare the
     labels in the file names; if the **reserved** one is newer (reinstated), move the cancelled
     file out of the folder and note it in the batch log (U6).
   - "the new version is invalid or ended, not updated" on a block: open the V5 block; if its
     status is cancelled, lost or refused, it must be cancelled in OPERA Cloud by hand (U5).

### 6.4 The post

1. Step 5 Post with Update changed records = Yes.
2. Do not start another post or move files while it runs.

### 6.5 After each batch (before the next one)

1. **Open steps** (Step 5 / Step 6): for every **Block link** row, check in V5 that the
   reservation still belongs to that block; if not, do not let it link: fix the reservation's
   block in OPERA Cloud by hand and tell the consultant (U3).
2. **`Failed_update` folder**: read each file's error.
   - "placeholder {{profile:N}} left in the update; not sent": V5 profile N is not in OPERA Cloud
     yet. Post profile N's export, then move the reservation file back into the export folder by
     hand (no command reads `Failed_update`, decisions 2026-11-24) **only if no newer export of
     that reservation was posted since**; otherwise re-export the reservation from V5 (U7, U1).
3. **`UPDATE` folder**: files with "status in OPERA Cloud is Cancelled": the reservation is active
   in V5 but cancelled in OPERA Cloud. Check V5; if active, reinstate it in OPERA Cloud by hand and
   update it from the next export (U6). Files with "in house" or "checked out": handle as in the
   earlier review (F-02).
4. **Reservation tracking** with a fresh V5 extract: every difference in Arrival, Departure, Room
   type, Booked room type, Block, Status or Rate code is a finding to fix before the next batch.
   A difference right after a batch usually means an older file was posted (U1), a block link
   went wrong (U3) or a reinstatement was missed (U6).
5. **Availability balance**: block pickup V5 against OPERA Cloud, and "block rooms not picked up";
   a block holding rooms that V5 released = a block cancelled in V5 (U5) or reservations out of
   their block (U3).
6. **Profiles changed in V5 after the first load (until 59d is built, U4)**: new or changed
   preferences and negotiated rates are not sent for a profile already in OPERA Cloud. Add them
   with Update OPERA Cloud → Update missing data, lines **Profile preference** and **Profile
   negotiated rate**; keywords, profile routing and commission codes by hand in OPERA Cloud. An AR
   number changed in V5: Update OPERA Cloud → **Create AR accounts** (L3). For a big batch, spot
   check 20 changed profiles in OPERA Cloud.
7. Write the batch in the batch log.

### 6.6 New PC, new or restored job store (L2)

Avoid it during the migration. If it happens, records found in OPERA Cloud by PMSID or block code
are taken as up to date without comparing: after the first post with the new store, run
Reservation tracking with a fresh V5 extract and re-export from V5 every reservation that differs.

### 6.7 Cutover batch

Follow the cutover sequence of docs/migration-risk-review-findings.md section 4 (freeze, business
date, interfaces off), plus: the folder and its `UPDATE` / `Failed_update` subfolders empty of
older batches before the final export (6.2.1); Open steps with no Block link, Reinstate or Block
cancel rows; Reservation tracking and Availability balance with no unexplained difference; then
Verify.

### 6.8 Which rules each phase removes

| Rule | Prevents | Not needed once |
|---|---|---|
| 6.2.1 never post an older batch's file after a newer batch | U1, L1 | 59b built (older exports are refused) |
| 6.2.3 move the older duplicate profile / block file out | U2 | 59a built |
| 6.3 block warnings, 6.5.1 check Block link rows | U3 | 59c built (still check Availability balance) |
| 6.5.6 profile preferences / negotiated rates by Update missing data | U4 | 59d built (AR number change stays manual if Q4 = warning) |
| 6.5.2 placeholder files in Failed_update | U7 | 59e built |
| 6.3 / 6.5.3 cancel vs reinstate checks | U6 | 59f built (reinstate stays by hand unless an operation is added) |
| 6.3 / 6.5.5 cancelled blocks by hand | U5 | 59g option 2 built; with option 1 the open step reminds you |
| 6.6 new store | L2 | 59h built |

---

## 7. Decisions requested (before the phases named)

1. **Q1 (59b):** an export older than the version in OPERA Cloud: sort it as Superseded (to
   `Success`) with a warning (suggested: nothing to do for it), or keep it in `UPDATE` for review?
2. **Q2 (59f):** do you have, or can you make, a V5 export of a reservation cancelled and then
   reinstated? Suggestion: compare labels for the cancel, and an open step "reinstate by hand"
   until a working reinstate request exists.
3. **Q3 (59g):** a block cancelled in V5 after the load: open step "cancel by hand" first
   (suggested), or the status path after a UAT test on HRSSG-UAT?
   **Answered 2026-12-06 (user): option 2, the update sends the cancel, after a working request
   and a UAT test on HRSSG-UAT; docs/decisions.md 2026-12-06.**
4. **Q4 (59d):** an AR number changed in V5 after the first post: warning only (suggested), or
   create the new account automatically?
   **Answered 2026-12-06 (user): delete the old account, then create the new one; a refused delete
   still creates the new one, with a warning; docs/decisions.md 2026-12-06.**
5. **Q5 (59h):** on a PMSID or block code match, compare and update when different under
   `updateChangedRecords` (suggested), or keep "match = up to date"?
   **Answered 2026-12-10 (user): compare with the read-back checks and update when different,
   version recorded, only with `updateChangedRecords` on; docs/decisions.md 2026-12-10.**
6. **Q6 (59a):** two files of one profile or block in one run: the newest wins with a warning
   (suggested, as for reservations since 18e), instead of today's error on the second file?
   **Answered 2026-12-06 (user): the newest wins with a warning, blocks too (no header-only
   exception); the older files go to Ignore, not to the newest file's folder; docs/decisions.md
   2026-12-06.**

Each answer goes into docs/decisions.md when the phase starts.

---

## 8. Verification of each phase (when the user starts it)

- From `go/`: `go build ./...`, `go vet ./...`, `gofmt -l .` prints nothing, `go test ./...`
  (golden tests in `testdata/` unchanged; `-update` never used).
- New table-driven tests with the fake cloud for every scenario of the finding.
- `post --dry-run` on a copy of HRSSG-UAT samples gives the same choice as the post.
- UAT only where a phase changes what is sent (59c, 59f, 59g option 2; 59d and 59e optional): one
  row on **HRSSG-UAT** only, dry run shown first, posted only after the user's "post" (CLAUDE.md
  rules 10 and 11). No production folder is touched.
