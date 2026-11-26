# Reservation override flags: what they do and how they can improve the reservation post

Status: research only. No build-plan phase, no code change, nothing posted to UAT.

## Context

OPERA Cloud checks a reservation when it is created through OHIP: is there a room left, is the
block open, is the room in service, is it the next room in the rotation. A migration is not a new
sale. The reservation already exists in V5, so a check that refuses it leaves a real guest out of
OPERA Cloud. Seven flags in the reservation body tell OPERA Cloud to skip one of these checks:

```json
"overrideBlockRestriction": true,
"overrideInventoryCheck": true,
"overrideOutOfServiceCheck": true,
"overrideRotationRoom": true,
"overrideRoomOwnership": true,
"overrideRoomFeatures": true,
"autoBorrowFromHouse": true
```

Our tool sends two of them today (`overrideRoomOwnership`, `overrideRotationRoom`). This document
explains all seven, where each one helps the migration, and what must be confirmed first.

## Where the flags sit (checked in `go/internal/ohip/spec/rsv.json` and `fof.json`)

All seven are properties of one reservation, beside `hotelId` and `roomStay`:

| Operation | Schema | Flags it has |
| --- | --- | --- |
| `postReservation` | `hotelReservationType` (each entry of `reservations.reservation[]`) | all seven |
| `putReservation` | `hotelReservationInstructionType` | all seven, plus `validateBlockRestrictions` |
| `postRoomAssignment` | `criteria.overrideInstructions` (`reservationRoomSelectionOverrideType`) | `overrideRotationRoom`, `overrideRoomOwnership`, `overrideRoomFeatures`, and its own names for the others: `outOfServiceRoom`, `inventoryRestriction`, `occupancyRestriction`, `dirtyRoom` |
| `postCombineShareReservations` | `combineShareInstructionType` | `overrideInventoryCheck`, `overrideMaxOccupancyCheck` |
| `deleteShareReservation` | query parameters | `overrideInventoryCheck`, `overrideMaxOccupancyCheck`, `overrideRateAvailabilityCheck` |

The key names and the level in the pasted snippet match the spec exactly. The spec gives a default
only for `overrideRoomOwnership` and `overrideRotationRoom` (both `true`); the other five have no
default, so leaving them out means the check runs.

## What each flag does

| Flag | Check it skips (spec wording in short) | Only matters when |
| --- | --- | --- |
| `overrideInventoryCheck` | "Override the Room Inventory Check if applicable": the reservation is accepted when the room type or the house has no room left on a night | a night is sold out up to the sell limit |
| `autoBorrowFromHouse` | "Force to borrow from house if borrow is required for the number of rooms requested; only applicable when the reservation is attached to a block" | a block reservation asks for a room type and night the block grid has no room left for |
| `overrideBlockRestriction` | "Block restrictions should be overridden when also sending `validateBlockRestrictions` as true" | the block has a restriction (closed, closed to arrival, min/max stay) on the stay dates |
| `overrideOutOfServiceCheck` | "Override the Room Out Of Service Check if applicable" | the body has a room number and that room is out of service on the stay dates |
| `overrideRoomFeatures` | The room feature preferences of the reservation (or the profile) are not checked against the features of the assigned room | the body has a room number and the Room Feature Validation OPERA Control is on |
| `overrideRotationRoom` | The assigned room need not be the next room in the rotation sequence | the Room Rotation OPERA Control is on (owner / timeshare hotels) |
| `overrideRoomOwnership` | The ownership of the assigned room is overridden | the Room Rotation OPERA Control is on |

Three points the names hide:

- **Out of service is not out of order.** No flag covers an out-of-order room. An out-of-order
  room is out of the inventory; a reservation in it is refused whatever we send.
- **`overrideBlockRestriction` names a second flag.** The spec ties it to
  `validateBlockRestrictions`, and that flag exists only in the `putReservation` schema ("when
  making an update to a block reservation"). What `overrideBlockRestriction` alone does in
  `postReservation` is not stated in the spec.
- **`autoBorrowFromHouse` takes the room from the house.** It does not create a room. If the
  house is also full on that night, the borrow needs `overrideInventoryCheck` as well, or it fails.

From Oracle's user guide (OPERA Cloud Services User Guide; not the API reference, which does not
describe these flags):

- Borrow in the UI: when the block has too few rooms of a room type, a Borrow action takes a room
  from another room type of the block, or from the house when the block is elastic (Elastic Block
  OPERA Control). The 25.1 release notes add a task "Auto Borrow Inventory from House When
  Updating Block Reservations". So the borrow may depend on the block being elastic and on a task
  of the user. Not confirmed for the API.
- Room rotation: a room that is not next in the sequence needs a rotation override reason in the UI.
- Room Feature Validation: in the UI it is a message, not a stop.

## What the tool does today

| Flag | Sent today | Where |
| --- | --- | --- |
| `overrideRoomOwnership` | yes, always `true` on create | `transform/reservation.go` ("as the original: the migration owns the room assignment") |
| `overrideRotationRoom` | yes, always `true` on create; also in `postRoomAssignment` with `sleepDiscrepantRoom` for a leg leaving a share (phase 19c, UAT 2026-11-02) | `transform/reservation.go`, `transform/checkin.go` |
| the other five | no | — |

Both flags are left out of the update body (`putReservation`): `createOnly` in
`transform/reservation_update.go`. The legacy tool sent the same two flags and nothing else
(reverse-engineering report, "Fixed values").

How the checks behind the five missing flags are handled today:

- **Inventory.** Pre-flight reads `getInventoryStatistics` and reports a shortfall as an error
  before posting. The hotel fixes it in OPERA Cloud. The tool never raises a sell limit
  (decisions.md 2026-10-08, 2026-10-09, 2026-10-22).
- **Block rooms.** A reservation with a block is not counted against the house; the block holds
  its own rooms. Adding rooms to a cloud block is out of scope (decisions.md 2026-10-08).
- **Block restrictions.** They are posted after the rates and blocks and **before** the
  reservations (`orchestrator/post.go`), so a closed block is already closed when its
  reservations arrive.
- **Out of service, room features.** No handling. A refusal is a failed reservation.

## How each flag can improve the post

### 1. `overrideOutOfServiceCheck` — recommended, low risk

In V5 a reservation can hold an out-of-service room; the room stays in the inventory. The OO/OS
utility (phase 16b) creates the same out-of-service ranges in OPERA Cloud. If it runs before the
reservations, a reservation with that room number can be refused. With the flag the reservation
goes in with its V5 room, as it is in V5.

- Send it only when the body has a room number.
- The same check exists at `postRoomAssignment` under the name `outOfServiceRoom`. The tool
  assigns the room there for share legs and for updates, so the two places belong together.
- No effect on availability figures.

### 2. `overrideRoomFeatures` — recommended, low risk

The room in V5 is the room the guest has or was promised. A feature preference that does not
match the room must not stop the migration. The flag does nothing when the Room Feature
Validation control is off.

- Send it only when the body has a room number, and in `postRoomAssignment`.
- Nothing is lost: the preferences are still stored on the reservation.

### 3. `overrideBlockRestriction` — useful, needs a UAT answer first

A V5 block can be closed and still hold picked-up reservations: the hotel closed it after the
pick-up. Because we post restrictions before reservations, those reservations can be refused.

There are two ways to solve it:

- Send `overrideBlockRestriction: true` on a reservation with a block. On an update of a block
  reservation the spec asks for `validateBlockRestrictions: true` beside it.
- Or post the block restrictions after the reservations. No flag needed, but the post order changes.

The flag is the smaller change. What is not known: whether `postReservation` honours it without
`validateBlockRestrictions`, and whether it also covers the block link step (`putReservation`
with `blockIdList`).

### 4. `autoBorrowFromHouse` — useful for blocks over their grid, changes house availability

A V5 block can have more pick-up than its grid on a night (V5 borrowed, or the grid was cut after
the pick-up). Today such a reservation fails, and the hotel must add rooms to the block. With the
flag OPERA Cloud takes the missing room from the house.

Consequences:

- House availability drops by each borrowed room. Pre-flight does not count block reservations
  against the house today, so a borrowed room is not in its forecast. Availability balance
  (phase 20g) would show the difference as unexplained unless it knows the borrow.
- If the house is full, the borrow fails unless `overrideInventoryCheck` is also sent.
- It may need an elastic block or a task on the integration user (see Oracle's notes above).
- It bends the 2026-10-08 decision ("adding rooms to cloud blocks is out of scope"). The tool
  would not change the grid, but the result for the hotel is close.

### 5. `overrideInventoryCheck` — the strongest flag, needs your decision

With this flag OPERA Cloud accepts a reservation on a sold-out night. Availability goes negative.

Where it is right:

- **In-house reservations.** The guest is in the room. Refusing the reservation is not an option;
  today the hotel must raise the sell limit first.
- **Nights that V5 itself has oversold.** The V5 availability report (phase 20g) already shows
  these nights. Posting them oversold is the faithful migration.
- **Share legs.** `postCombineShareReservations` has the same flag. Two legs of one room are
  counted as two rooms until they are combined, so the second leg can hit a full night that is
  not really full.

Where it is wrong:

- When the shortfall comes from a setup difference (fewer rooms in the cloud room type, a wrong
  room type mapping, a missing out-of-order release). The flag hides the difference; the hotel
  finds it later as negative availability. Today pre-flight shows it before anything is posted.

It conflicts with the standing decisions (2026-10-08: "cloud inventory belongs to the hotel";
2026-10-22: "a shortfall is an error … nothing is trimmed"). Hard rule 9 says decisions.md wins,
so this flag needs a new decision from you. My recommendation:

- Off by default. A setting the hotel switches on, like `postCardNumbers`.
- Pre-flight keeps reporting every shortfall. With the setting on, the shortfall becomes a
  warning that lists the room type nights that will be oversold, not an error.
- Always on for in-house reservations may be acceptable on its own; that is your call.

### 6. `overrideRoomOwnership` and `overrideRotationRoom` — already used, one gap

Nothing to change on create. The gap: both are left out of `putReservation`. An update that
changes the room of a reservation in a hotel with Room Rotation on could be refused. The spec
default is `true`, so OPERA Cloud may apply it anyway. Only worth a check if a hotel with Room
Rotation is migrated.

## Main use case: shares with many sharers (user, 2026-11-14)

The snippet comes from a working request, and its main use is shares. A wedding or a meeting can
have 5 to 10 reservations sharing one room. Each sharer is created as its own reservation before
it is joined, so for a short time a 10-sharer room asks for 10 rooms of that room type. When the
room type has fewer rooms left, the second or third sharer is refused and the share can never be
built.

Why it happens in our tool:

- Every reservation of the run is created first; the share joins run after, as a later step. So
  all the sharers of all the shares hold a room at the same time.
- Pre-flight (`preflight/online.go`) has no share rule: it counts each leg as one room, so it
  reports a shortfall that does not exist once the legs are joined.

Recommended use of the flags:

| Step | Flag | Value |
| --- | --- | --- |
| Create the main leg | none | The normal inventory check stays. The room of the share must really exist. |
| Create each joining leg | `overrideInventoryCheck` | `true`. The leg is oversold only until it is joined. |
| Join (`postCombineShareReservations`) | `combineShareInstruction.overrideInventoryCheck`, `overrideMaxOccupancyCheck` | `true`. Ten guests in one room can pass the maximum occupancy of the room type. |
| Assign the room after the join | as today | `overrideRotationRoom`, `sleepDiscrepantRoom` |

After the join the share holds one room, as in V5, so availability ends where it should. This is
why the override is safe here and not for a normal reservation: the oversell is temporary and
the tool removes it itself. It does not need the general setting of section 5; it can be limited
to joining legs.

What must go with it:

- Pre-flight counts a share as one room (the main leg), not one per leg. Otherwise it still
  stops the run with an error before the override is ever used.
- A join that fails leaves a leg as a separate reservation holding an oversold room. It must be
  reported clearly (it is already an open step, "Share join"), because the hotel has to join or
  cancel it by hand.
- A joining leg that will not be joined (partner's stay is over, the rooms differ) is a normal
  reservation and gets no override.

Shares inside a block (a wedding usually is one): the block grid holds one room per shared room,
so the joining legs are over the grid, not only over the house. Then `overrideInventoryCheck`
may not be enough and `autoBorrowFromHouse` (and `overrideBlockRestriction` for a closed block)
may be needed on the joining legs. The working request sends all seven flags, so it does not
show which one did the work. Two things are not known: which flag lets a block sharer through,
and whether a room borrowed from the house goes back after the join.

An alternative without any override: `postCombineShareReservations` can create the sharers
itself from profiles (`newReservations`, "create sharers from profiles"), so no separate
reservation exists before the join. It carries only dates, guest counts, rates, guarantee and
payment method, so the sharer's own V5 reservation ID, comments and other data would need a
second call. Not tried on UAT. I would keep it as the fallback if the override is refused.

## Summary

| Flag | Recommendation | Send when | Needs your decision |
| --- | --- | --- | --- |
| `overrideOutOfServiceCheck` | add | the body has a room number | no |
| `overrideRoomFeatures` | add | the body has a room number | no |
| `overrideBlockRestriction` | add after the UAT answer | the reservation has a block | no |
| `autoBorrowFromHouse` | add behind a setting | the reservation has a block | yes (2026-10-08) |
| `overrideInventoryCheck` | add behind a setting, off by default | setting on; or in-house | yes (2026-10-08, 2026-10-22) |
| `overrideRoomOwnership`, `overrideRotationRoom` | keep as they are | always (today) | no |

Sending all seven as `true` on every reservation, as in the pasted snippet, is the simplest and
is what a one-off migration script would do. I do not recommend it for this tool: it switches off
the inventory check for every reservation, so pre-flight and the Availability balance lose their
meaning, and a mapping mistake shows up only after the post.

## What is not confirmed

The spec is not proof of how OPERA Cloud behaves (CLAUDE.md, working style; decisions.md
2026-10-26). None of the five new flags has been sent to UAT by this tool, and
`docs/ohip-templates/` has no `postReservation` template.

1. Is the pasted snippet from a request that worked? If yes, the whole request would be the
   template for `postReservation`, and it settles the key names and the level.
2. Does the integration user need a task or permission for each override? In the UI several of
   them are tied to tasks.
3. Does `overrideInventoryCheck` work alone, or does OPERA Cloud also want an
   `overrideInstructions` entry (`type: "AVAILABILITY"`, with a reason code)? The spec has both.
4. Does `overrideBlockRestriction` work in `postReservation` without `validateBlockRestrictions`?
5. Does `autoBorrowFromHouse` work on a block that is not elastic?
6. Does a flag that does not apply (no room number, no block, control off) get ignored, or does
   OPERA Cloud answer with an error? The spec says "if applicable" for two of them only.
7. Is the override recorded on the reservation (visible to the hotel), or silent?

Each question can be answered with one reservation on UAT, built to hit the check: a sold-out
night, a closed block, a block with a full grid, an out-of-service room. For
`overrideInventoryCheck` and `autoBorrowFromHouse` the full test process is in the next section.

## Use cases and test process for `overrideInventoryCheck` and `autoBorrowFromHouse`

Purpose: find out on UAT how the two flags really behave, so the plan is built on results and
not on the spec. Nothing here is a plan or a design; the last table says which design question
each result answers.

### Use cases

| # | Use case | V5 situation | What fails today | Flag expected to help |
| --- | --- | --- | --- | --- |
| U1 | Share with many sharers, no block | 5 to 10 reservations share one room (wedding, meeting) | The joining legs are created before the join and each asks for a room; the room type runs out | `overrideInventoryCheck` on the joining legs and on the join |
| U2 | Share with many sharers, in a block | The same, and the room comes from a block grid | The joining legs are over the block grid | `autoBorrowFromHouse`, `overrideInventoryCheck`, or both: not known |
| U3 | Block picked up over its grid | The block has more reservations than rooms on a night (V5 borrowed, or the grid was cut later) | The reservation over the grid is refused | `autoBorrowFromHouse` |
| U4 | In-house guest on a sold-out night | The guest is in the room; the cloud room type is full | Pre-flight error; the hotel must raise the sell limit | `overrideInventoryCheck` |
| U5 | Night oversold in V5 | V5 availability is negative for the room type | Pre-flight error | `overrideInventoryCheck` |
| U6 | Stay extended into a sold-out night | A changed reservation is updated (`putReservation`) | The update is refused | `overrideInventoryCheck` in the update |

U1 and U2 are the main cases (user, 2026-11-14). U4 to U6 need the decision of section 5.

### Before the first test

1. **Template.** The full working request the snippet comes from, saved as the `postReservation`
   template (`docs/ohip-templates/`, with your OK: shared folder). Every test body is this
   template with only the flags changed. If the working share request has a join call too, that
   one as well.
2. **Hotel and dates.** UAT only (HRSSG). One room type with few rooms and a block of nights far
   from other test data, so a wrong result disturbs nothing.
3. **Sold-out state.** The room type must be at 0 available on the test nights. Either the hotel
   lowers the sell limit in OPERA Cloud for those nights, or the nights are filled with normal
   reservations. Note which, because test A9 depends on it.
4. **Profiles.** Use test profiles that already exist. A profile cannot be deleted in OPERA Cloud.
5. **Test block.** One block on the same room type with a grid of 1 room per night, status that
   deducts inventory. If the Elastic Block control is on at UAT, a second block set up as elastic.
6. **Integration user.** Note the user's role. If a test is refused for a permission, the task
   name in the error is a result to record.

### What to record for every test

- The request body (no card data) and the flags sent.
- The HTTP status, and for a refusal the error code and the full text. The tool must later
  recognise this refusal.
- Availability before and after, for the room type and for the house
  (`getInventoryStatistics`, RoomsAvailabilitySummary, the flags of decisions.md 2026-10-09).
- For a block test: the grid before and after (`getBlockAvailability`): rooms blocked, picked
  up, available.
- The reservation read back (`getReservation`): is the override visible on it, and how.
- What OPERA Cloud shows on screen for the night (availability, the reservation, the block).

Rules for every post: one request at a time, shown first as a dry run, sent after your "post"
(as for all UAT acceptance posts). After each test the reservations are cancelled and
availability is read again; it must be back at the starting figure before the next test.

### Tests A: `overrideInventoryCheck`

Starting state: test room type at 0 available on the test nights, house still has rooms.

| # | Test | Body | Question it answers |
| --- | --- | --- | --- |
| A0 | Baseline | No flag | Is the reservation refused, and with which error code and text? |
| A1 | Flag alone | `overrideInventoryCheck: true` | Is it accepted? Does availability go to -1? |
| A2 | Flag with a reason (only if A1 is refused) | A1 plus one `overrideInstructions` entry, `type: "AVAILABILITY"`, with a reason code | Is a reason needed? Which codes are valid? |
| A3 | House full too | A1, on a night where the house is also at 0 | Does the flag pass the house level, or only the room type level? |
| A4 | Flag not needed | A1, on a night with rooms available | Is the flag ignored without an error, and is nothing recorded on the reservation? |
| A5 | Flag false | `overrideInventoryCheck: false` | Same result as A0? (rule 1: we never send a value we do not understand) |
| A6 | Share, no block (U1) | Main leg without flag on the last room; two joining legs with A1; then the join | See the steps below |
| A7 | Joining leg not joined | One A1 leg, cancelled before the join | Does availability go back by one? |
| A8 | In-house (U4) | A1 with arrival on the business date and a room number, then the check-in | Does the check-in run the inventory check again? |
| A9 | Over the physical rooms | A1 when the room type is full to its real room count, not only to a lowered sell limit | Does the flag pass the physical limit as well as the sell limit? |
| A10 | Update (U6) | `putReservation` that extends an existing stay into a sold-out night, with the flag | Does the flag work in an update? |

A6 in steps, with availability read after each one:

1. Main leg created on the last room: availability 0.
2. First joining leg with the flag: expected -1.
3. Second joining leg with the flag: expected -2.
4. Join of the first leg **without** the join flags: is it refused? With which text?
5. Join with `combineShareInstruction.overrideInventoryCheck: true`: accepted? Expected -1.
6. Join of the second leg: expected 0, the figure of step 1.
7. One more joining leg with a guest count that passes the maximum occupancy of the room type,
   joined without and then with `overrideMaxOccupancyCheck: true`. (Our tool posts sharers with
   0 adults, so this step shows whether that flag is ever needed.)
8. Room number assigned after the join, as the tool does today.

The result that matters most: availability after step 6 equals availability after step 1.

#### Results, phase 25a (UAT HRSSG, 2026-11-18)

Room type S1KB at 0 available on 2027-03-10 to 03-12 (sell limit lowered by the user). V5 IDs
990001 (main) and 990002 (joining), the tool's own bodies; no hotel template for `postReservation`.

| # | Result |
| --- | --- |
| A0 | Joining leg without the flag: HTTP 400, code `RSV00138`, "There are not enough rooms available on Room Type level". OPERA Cloud answered (pre-flight reported the shortfall but did not hold the leg back) |
| A1 | Same leg with `overrideInventoryCheck: true`: accepted (cloud 989419, confirmation 26855216). The -1 was not read on its own |
| A6 step 4 | Join without `combineShareInstruction.overrideInventoryCheck`: accepted (main 988663). The join flag is not needed |
| A6 step 6 | After the join S1KB read 0, the same figure as before the joining leg |
| Cancel | Both legs cancelled (`postCancelReservation`, reason OTH). The first cancel of 988663 was refused: HTTP 400, `OPERAWS-GEN01292`, "This reservation is being changed by user ..." (open in the OPERA Cloud screen); the retry worked. S1KB back at the starting figure (user) |

Not read: the room number, the share on both legs (`getReservation`), whether the override is
visible on the reservation, A2 to A5 and A7 to A10, steps 2, 3, 5, 7 and 8 of A6.

### Tests B: `autoBorrowFromHouse`

Starting state: test block with a grid of 1 room per night on the test room type; one normal
block reservation has picked up that room; the house still has rooms of the room type.

| # | Test | Body | Question it answers |
| --- | --- | --- | --- |
| B0 | Baseline | Second block reservation, no flag | Refused? Error code and text (not the same as A0?) |
| B1 | Borrow, normal block (U3) | `autoBorrowFromHouse: true` | Accepted on a block that is not elastic? Where is the room counted: block grid, house, or both? |
| B2 | Borrow, elastic block | B1 on the elastic block | Does it work only here? Does the grid grow? |
| B3 | Inventory flag instead | `overrideInventoryCheck: true`, no borrow | Does the inventory flag alone pass a full block grid? |
| B4 | Borrow, house full | B1 when the room type is at 0 in the house | Refused? Then again with both flags: accepted? |
| B5 | Share in a block (U2) | Main leg on the grid room; joining legs tried with (a) inventory flag only, (b) borrow only, (c) both; then the join | Which flag lets a block sharer in? After the join: is the borrowed room back in the house, and does the block show 1 room picked up? |
| B6 | Block link | Reservation created without a block, then `putReservation` with the block and the flag | Does the flag work in the tool's block link step? |
| B7 | Cancel | The B1 reservation cancelled | Does the room go back to the house? Does the grid change? |
| B8 | No block | The flag on a reservation without a block | Ignored without an error? |
| B9 | After the cut-off | B1 on a block whose cut-off date has passed | Is a borrow still possible, or is the reservation taken from the house without it? |

B5 is the test for the wedding case and should be read with A6: the same steps, the same figures
after each step, plus the block grid.

#### Results, phase 38a (UAT HRSSG, 2026-11-26)

Block SHB140427X = 165546, DEF, DXKB 1 room on 2027-04-14 and 15 (not elastic). First guest
8480201 = 1028880 (RACK, in the block) holds the room. Second guests on SHARE (mapped to NORATE),
the tool's own bodies; job store copy `hotels/HRSSG-UAT/runs/uat-38a`.

| # | Result |
| --- | --- |
| B0 | 8480202, no flag: HTTP 400, "There are no more rooms available for room type DXKB on 2027-04-14 for Block SHB140427X; There are no more rooms available for room type DXKB on 2027-04-15 for Block SHB140427X" (no code in the text) |
| B3 / B5 (a) | 8480203, `overrideInventoryCheck: true`: HTTP 400, the same text. The inventory flag does not pass a full block grid |
| B5 (b) | 8480204, `autoBorrowFromHouse: true` (setting `shareAutoBorrow`, run 20261126-094510): HTTP 400, the same text. No borrow from the house on this non-elastic block |

| B6 | 8480205 created **without** the block (test switch `shareWithoutBlock`, run 20261126-094607): POST 201 = 1029012 (a house DXKB room for the moment); joined onto 1028880 in the same run (`postCombineShareReservations` 201, read back as a sharer). Link run 20261126-094701: the read of 1029012 shows block 165546 on every night, so no link was sent (`matched`). **The join puts the second guest into the first guest's block by itself** |

Not run yet: B1, B2, B5 (c). Not read: block pickup and DXKB house availability after the join (expected: pickup 1, the house room back).

### Order

A0, A1 (A2 only if needed), A4, A5: the flag itself. Then A6 and A7: the main use case. Then B0,
B1, B3, B5: the block. The rest (A3, A8 to A10, B2, B4, B6 to B9) only for the use cases you
decide to build.

### What each result decides for the plan

| Result | Design question it answers |
| --- | --- |
| A0, B0 error codes | How the tool recognises "no inventory" and "block full" in a refusal |
| A1, A2 | The flag alone is enough, or a reason code becomes a setting or a mapping |
| A3, A9 | How far pre-flight can relax: room type only, house too, physical rooms too |
| A4, A5, B8 | The flag can be sent always, or only where it applies |
| A6 steps 2 to 6 | Joining legs can be created before the join; pre-flight may count a share as one room |
| A6 step 4 | The join needs its own flags or not |
| A6 step 7 | `overrideMaxOccupancyCheck` is needed or not |
| A7, B7 | What a failed or cancelled leg leaves behind, and what the open-steps report must say |
| A8 | In-house reservations need the flag at check-in as well, or only at create |
| A10, B6 | The update and the block link step need the same flag |
| B1, B2 | The borrow works on every block or only on elastic blocks (a pre-flight check on the block) |
| B3, B5 | Which flag a block sharer gets |
| B4 | Whether the two flags are ever sent together |
| B5 after the join | Whether the Availability balance must know about borrowed rooms |
| Permission errors | Which task the hotel must give the integration user before a migration |

A test that ends with a result other than expected is still a result: it goes in
`docs/decisions.md` with the date, the hotel and the error text, as the earlier UAT findings.

## What a change would touch (for a later plan, not planned here)

- The create body changes, so the golden files in `testdata/expected/` change (hard rule 6,
  `/curate-expected`, your review).
- `docs/decisions.md` gets a row for each decision above; `docs/ohip-operations.md` and
  `docs/cli-contract.md` change only if a setting is added.
- Pre-flight availability, the block link step, the share combine and `postRoomAssignment` each
  have their own form of the same override, so they should follow the same rule as the create.

## Sources

- `go/internal/ohip/spec/rsv.json`: `hotelReservationType`, `hotelReservationInstructionType`,
  `combineShareInstructionType`, `overrideInstructionType`, `deleteShareReservation`.
- `go/internal/ohip/spec/fof.json`: `reservationRoomSelectionOverrideType`.
- `docs/decisions.md` rows 2026-10-08, 2026-10-09, 2026-10-22, 2026-10-31;
  `docs/reverse-engineering-report.md` ("Fixed values").
- Oracle OPERA Cloud Services User Guide:
  [Creating Reservation Using the Rooming List](https://docs.oracle.com/en/industries/hospitality/opera-cloud/25.2/ocsuh/t_manually_entering_a_block_reservation.htm) (Borrow),
  [About Room Rotation](https://docs.oracle.com/en/industries/hospitality/opera-cloud/25.1/ocsuh/c_admin_inventory_about_room_rotation.htm),
  [Configuring Rotation Override Reasons](https://docs.oracle.com/en/industries/hospitality/opera-cloud/24.3/ocsuh/t_admin_inventory_configuring_rotation_override_reasons.htm),
  [Assigning a Room to a Reservation](https://docs.oracle.com/en/industries/hospitality/opera-cloud/24.2/ocsuh/t_managing_reservations_assigning_rooms_to_a_reservation.htm) (Room Feature Validation),
  [25.1 release notes](https://docs.oracle.com/en/industries/hospitality/opera-cloud/25.1/oprnc/G18819_04.pdf) (auto borrow task).
