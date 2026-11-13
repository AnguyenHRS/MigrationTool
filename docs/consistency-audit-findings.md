# Consistency audit: the findings outside phase 21, with a proposed resolution each

Status: explanation and proposals only. No build-plan phase, no code change. Written 2026-11-13.

## Context

The audit of 2026-11-13 looked for anything that can leave OPERA Cloud different from V5. The
six cases where a file is sorted into Success while a step is still open are phase 21
(docs/build-plan.md). This file covers the rest: profile match, the reservation duplicate
search, the block key, AR accounts, and V5 fields that are read but not sent.

How to read it:

- **Confirmed** = read in the code at the place named.
- **To verify** = a risk that depends on how OPERA Cloud behaves; it needs one UAT probe (one
  row, after the user's "post") before anything is built.
- Oracle's online documentation could not be opened during the audit. OPERA Cloud behaviour here
  comes from the specs in `docs/ohip-specs/` and the UAT results in `docs/decisions.md`.
- The profile transformer, rates, packages, restrictions, stays and the utilities were only
  skimmed. Their field lists are not complete here.

## Summary

| # | Finding | State | Risk | Proposed resolution | Needs |
| --- | --- | --- | --- | --- | --- |
| B1 | A profile with few identity values merges with another guest, or is blocked | Confirmed | High | Strict comparison of the necessary fields, tie-break, stay history, then the oldest; V5 ID stamp on every profile | Phase 22 (22a built 2026-11-13, UAT check open) |
| B2 | Profile search reads 20 hits only | Confirmed | Medium | Read every page, or refuse a search that is too wide | None |
| B3 | Two identical profiles in one run, search too early | To verify | Medium | Remember this run's creates by identity | UAT probe |
| B4 | A matched profile gets none of the V5 data | Confirmed | Medium | "Add what is missing" on a match, report differences | Decision |
| B5 | Profile first created from a reservation file keeps the short copy | Confirmed | Medium | Seed no version for an embedded copy | Decision |
| B6 | With a record limit, a profile that is only inside a reservation file never comes | Confirmed | Low | Validate names it; allow it after the first post | Decision |
| C1 | Reservation duplicate search sends no status filter | To verify | High | Ask for every status | UAT probe |
| C2 | A refused check-in becomes a No Show at End of Day | To verify | High | Check-in list before End of Day; Verify blocks | Decision |
| C3 | WAITLIST, NOSHOW, PROSPECT are not migrated | Confirmed | Medium | Count them per status; decide each | Decision |
| C5 | Files in UPDATE are never read again | Confirmed | Medium | Verify lists them as open | None |
| C6 | Shares of three or more are not joined | Confirmed | Medium | Join every leg to the rated leg | Sample export |
| C7 | A reservation removed in V5 with no new message stays active | Confirmed | Low | Already shown by Reservation tracking | None |
| D1 | The block code is the only key | Confirmed | Medium | Key = code + start date; search with dates | Decision, UAT probe |
| D2 | Sub-blocks are refused | Confirmed | Low | Later phase, needs a sample | Sample export |
| D3 | Block fields read, not sent | Confirmed | Low | Decision table per field | Decision |
| E1 | AR account only while the profile file is in the run | Confirmed | Medium | AR step from the job store | None |
| E2 | No address of the AR address type = no account | Confirmed | Medium | Validate reports it before the post | None |
| E3 | Credit limit, terms, contact not migrated | Confirmed | Low | Decision table per field | Working request |
| E4 | AR number already on another profile | Confirmed | Low | Follows B1 | None |
| F1 | Discount type is not read | Confirmed in code, effect to verify | Medium | Read the type; percent as percent | Sample, decision |
| F2 | Guest counts and charged room type from the first rate period only | Confirmed | Low | Warn when a later period differs | None |
| F3 | Commission on the reservation always off | Confirmed | Medium | Decision; follows the agent commission | Decision |
| F4 | Other reservation fields read, not sent | Confirmed | Low | Decision table per field | Decision |
| F5 | Unknown XML elements are warnings under a closed Details | Confirmed | Low | Count them on the Check card | None |

---

## B. Profiles

### How the match works today

Before a profile is created, the tool searches OPERA Cloud (`getProfiles`) and compares each hit
on the identity fields: type, name, given name, e-mail, phone, birth date, address, membership
number, ID number (decisions.md 2026-10-09; `go/internal/orchestrator/dedupe.go`). One hit that
matches on every field = that cloud profile is used. Several = error, not posted. None = created.
A cloud profile carries no V5 profile ID: I found no stamp in the profile body
(`go/internal/transform/profile.go`), so the identity fields are the only link.

### B1. A profile with few identity values merges or is blocked (confirmed, high)

**What happens.** "Fields empty in V5 are not compared" (`dedupe.go:220-223`, `eq`). A V5 guest
with only a surname and a given name is compared on those two alone.

- Example 1: OPERA Cloud has John Smith with an e-mail. V5 has another John Smith with no e-mail,
  phone or address. The second matches the first on every value it has. They become one profile,
  and the reservations of both guests hang on it. Profiles cannot be deleted, and a merge cannot
  be undone.
- Example 2: OPERA Cloud has two John Smiths. The third V5 John Smith without details matches
  both: "2 cloud profiles match exactly; not posted" (`post.go:927-928`). Every reservation of
  that guest waits for ever.

**Resolution (your decisions of 2026-11-13; built in phase 22a, not yet tried on UAT).** Three
rules, applied in this order to the candidates of the search. They replace the "minimum identity"
proposed first.

1. **Strict comparison on the necessary fields.** For each necessary field both sides must say
   the same: a field empty in V5 must be empty in the cloud, and a field filled in V5 must hold
   the same value in the cloud. Any difference means another person, and a new profile is
   created, with a warning that names the cloud profiles the search found.
   - Necessary fields (the `profileMatchFields` list): profile type, last name or company name,
     first name, e-mail, phone, birth date, ID number, membership number, address (street, city,
     postal code, country).
   - Fields with several values (e-mails, phones, memberships, ID numbers, addresses) are
     compared fully strict: V5 and the cloud must hold the same values. A second e-mail or one
     more phone in the cloud is a difference. Only the primary name is compared; alternate names
     are not identity.
   - Internal fields, not compared: cloud profile ID, created and updated date and user, owning
     hotel, active flag, and what is not identity (notes, preferences, keywords, AR number).
2. **Tie-break when two or more candidates still match.** Title, language and nationality from
   the details already read are compared with V5. The candidate closest to the V5 profile wins.
3. **Stay history, then the lowest ID.** Of the candidates still equal, the one that holds the
   most stay history at this hotel is used (past and future reservations, one `getProfile` per
   tied candidate). If that is equal too, the lowest OPERA Cloud profile ID (the oldest). The
   rule always gives the same answer, also on a re-run with a new job store and with several
   workers. A profile is no longer blocked.

The chosen cloud ID is saved to the job store as a match, as a single match is today, and the
reservations are created on it. A warning says "matched 1 of N cloud profiles equal in every
identity field" with the other cloud IDs, so the hotel has the list of real duplicates to merge
in OPERA Cloud.

| V5 profile | Cloud candidates | Before | With the three rules |
| --- | --- | --- | --- |
| Name only | Two, both with e-mail and city | Blocked | New profile created |
| Name only | One, with e-mail and city | Merged without asking | New profile created |
| Name only | One, name only | Merged | Matched |
| Name and e-mail | One with that e-mail and nothing else | Merged | Matched |
| Name and e-mail | One with that e-mail plus a phone | Merged | New profile created (duplicate with the same e-mail) |
| Name and e-mail | Two identical in every necessary field | Blocked | Matched (1 of 2): tie-break, stay history, then the oldest |

**Trade-off.** The strict rule trades a wrong merge (cannot be undone) for a possible duplicate
(the hotel can merge it in OPERA Cloud). Two candidates that pass rule 1 are equal in every
necessary field, so they are almost certainly one person entered twice, and using either is right
for the reservation.

**Still open.**

- If the hotel's cloud profiles were enriched by another system (CRS, loyalty), returning guests
  are created again (row 5; accepted by you on 2026-11-13).
- A profile edited in OPERA Cloud after the migration no longer matches on a re-run with a new
  job store; a second profile is created. The V5 ID stamp (phase 22b) closes this.
- A later merge in OPERA Cloud (to verify). If the hotel merges the duplicates and keeps the other
  profile, the ID in the job store may no longer exist. One UAT probe is needed to see how OPERA
  Cloud answers a reservation on a merged-away profile.
- OPERA Cloud may store a value differently from what was sent (a phone format, address lines).
  The UAT check of 22a shows it: a profile the tool created must match itself.

**V5 ID stamp on every profile (phase 22b, planned).** Each profile created or matched gets its
V5 profile ID as a keyword of the type in setting `v5IdKeywordType` (the `putProfile` keyword step
of phase 17e is verified on UAT). The duplicate search asks for that keyword first. An exact,
cheap match for every re-run, a lost answer, a new job store and a second hotel from the same V5
database (docs/multi-hotel-chain-profiles.md proposes the same). Removing the keywords after the
migration is a Post migration utility of its own (phase 22c); it waits for a working `putProfile`
request that removes a keyword.

**Needs.** The UAT check of 22a (one 1-row profile file, after your "post"); for the stamp, the
keyword type created in OPERA Cloud; for 22c, the working request.

### B2. The search reads 20 hits only (confirmed, medium)

**What happens.** `searchLimit = 20` (`go/internal/ohip/crm.go:37`). A search that returns more
than 20 hits (a common surname with no other value) is cut. The real match can be outside the
page; the tool then sees "no match" and creates a duplicate.

**Resolution (built in phase 22a).** The following pages are read while the answer says there
are more, up to 200 hits. Above that the profile is not created: the search is an error ("more
than 200 profiles match this name; too many to compare"). B1's strict comparison needs every
candidate of the search, so the pages are read in every case.

### B3. Two identical profiles in one run (to verify, medium)

**What happens.** Two V5 profiles with one identity are posted one after the other under a lock
(`post.go:847-850`). The second search runs right after the first create. If OPERA Cloud's search
does not see a new profile at once, the second is created too. The waits of 5 and 20 seconds
exist only after a lost answer.

**Proposed resolution.** Keep, for the run, a map of identity → cloud ID of the profiles the run
created or matched. The second profile finds the first in that map without asking the cloud. No
OHIP call added, and no dependence on the search index.

**Needs.** A UAT probe is useful but not required: the map is right either way.

### B4. A matched profile gets none of the V5 data (confirmed, medium)

**What happens.** On a match only the keyword, preference, AR and commission steps run
(`post.go:918-926`, `866-877`). The V5 notes, memberships, further addresses and phones, UDFs and
ID documents are not written. No version is recorded, so a later export counts as "changed".

**Proposed resolution (your decision).** On a match, add what is missing and change nothing that
exists: a further phone, e-mail, address, membership, note, each only when the cloud profile does
not have it; every difference in a value that exists (another address, another name line) is a
warning, not written. This is the "first value wins" rule of the chain document, applied to one
hotel. It reuses the read and compare of the profile update (phase 19b,
`transform.ProfileUpdate`).

**Alternative.** Leave matched profiles as they are and only list them in the Open steps report
as "matched, V5 data not written", for the hotel to review.

### B5. Profile first created from a reservation file (confirmed, medium)

**What happens.** Posting reservations before the profile export creates each guest from the copy
inside the reservation file. That profile is then "done". When the profile file comes later, it
counts as a changed export: with Update changed records off it goes to UPDATE, with it on it is
updated (`plan.go:614-621`, `update.go:88-93`). In the first case the fuller profile is never
applied.

**Proposed resolution.** A profile created from an embedded copy is marked as such in the job
store. Its own profile file, when it first arrives, is not "changed": it is the first full
version and is sent as an update whatever the switch says (a PUT of the whole profile, as phase
19b). Also: Check warns when a folder holds reservation files but no profile file for their
guests ("post the profile export first").

### B6. Record limit and profiles only inside a reservation file (confirmed, low)

**What happens.** With "Post X records", a profile inside a reservation or block file is never
created (decisions.md 2026-11-07, `post.go:800-809`). If the profile export does not hold that
profile, the reservation waits on every run.

**Proposed resolution.** Check names these profiles before the post ("guest 12345 is only inside
reservation file …; no profile file"). After the first post of a folder has sent something (the
moment the screen offers "Post the rest"), the limit rule no longer applies to embedded profiles.
This needs your decision, since it amends 2026-11-07.

### B7. Hotels of one chain

Not repeated here: docs/multi-hotel-chain-profiles.md. B1's stamp and B4's "add what is missing"
are its first two building blocks.

---

## C. Reservations

### C1. The duplicate search sends no status filter (to verify, high)

**What happens.** Before every create the tool searches by PMSID = V5 reservation ID
(`go/internal/ohip/rsv.go:64-69`). It sends the external reference only. The operation also has
`searchTypes` (Any, Cancellation, CheckedOut, NoShow, …) and `reservationStatuses`
(`docs/ohip-specs/property/v1/rsv.json`). The spec does not say what the default returns. If the
default leaves out cancelled, no-show or checked-out reservations, such a reservation is "not
found" and created a second time.

**When it matters.** Not in a normal run: the job store knows the reservation and no search is
made. It matters with a new or lost job store, a restore of an older store, a second PC, or a
reservation the old tool posted and the hotel then cancelled.

**Proposed resolution.**

1. UAT probe, read-only: search by PMSID for a reservation the tool posted and cancelled (UAT has
   some from phase 11), once as today and once with `searchTypes=Any` (or the status list). No
   post is needed.
2. If the default hides them: send the filter that returns every status. A cancelled hit is then
   "found": the create is not sent, and the reservation is reported as cancelled in OPERA Cloud.
3. Whatever the probe says, back up the job store: the app copies `store.db` into the run folder
   before each live post, so a lost store can be put back.

### C2. A refused check-in becomes a No Show (to verify, high)

**What happens.** A V5 in-house guest is created as Reserved with arrival on the business date,
then checked in. OPERA Cloud can refuse the check-in (room not clean, room taken, card
authorisation; decisions.md 2026-10-22). The reservation stays Reserved, due in. If the hotel
runs End of Day, a due-in that did not arrive is normally turned into a No Show and its room is
released. A guest who is in the house is then a No Show in OPERA Cloud. (End of Day behaviour is
from general OPERA knowledge, not verified here.)

**Proposed resolution.**

1. Phase 21 already keeps the file and lists the check-in in the Open steps report, and the fifth
   Verify check blocks "Mark migration complete".
2. Add one line to the Post card when a check-in is open: "N in-house guests are not checked in.
   Do not run End of Day before they are." with the button to the report.
3. Your decision: whether `checkInIgnoreWarnings` (today a settings-file value only) becomes a
   tick box on Review and Post. It removes most refusals (room status), not the card one.
4. Room status first: the Room status utility run before the reservation post puts the rooms in
   their V5 state, which removes the "room not clean" refusals. The step order on the Post
   migration overview could say so.

### C3. Statuses that are not migrated (confirmed, medium)

**What happens.** Only RESERVED, INHOUSE and, with the switch, CANCELED are posted
(`go/internal/transform/reservation.go:91-93, 139`). Any other V5 status is the error
"reservation status not supported". It is visible, the file is Failed in Check, and the
reservation is missing in OPERA Cloud.

**Proposed resolution.** Check counts these per status in its outcome line, so the hotel sees
"12 WAITLIST, 3 NOSHOW not migrated" instead of 15 errors. Then one decision per status:

| V5 status | Proposal |
| --- | --- |
| WAITLIST | Create as waitlisted: needs a working request (the create body's status and a waitlist reason) |
| NOSHOW with a night left | Ignore, like a stay that is over |
| PROSPECT | Ignore (V5 does not deduct it either, decisions.md 2026-11-09) |
| CHECKEDOUT | Ignore; the stay history is the Stay files (phase 12) |

### C4. A stay that is over is not posted (by decision)

Decisions.md 2026-10-25. One consequence to keep in mind: a guest-ledger balance of a guest who
departs on the business date has no reservation to be posted on, unless `dueOutRatePlanCode` is
set. No change proposed; the Guest ledger check already reports such a line as Waiting.

### C5. Files in UPDATE are never read again (confirmed, medium)

**What happens.** With Update changed records off, a file whose record is in OPERA Cloud and
whose export changed is moved to the UPDATE folder (decisions.md 2026-10-31). The folder is never
read. If the later batch with the switch on is forgotten, date changes and cancellations made in
V5 after the first post are not in OPERA Cloud.

**Proposed resolution.** The job store already knows these records (create done, another file
hash seen). Record that fact as an open step "Update waiting" when the file is set aside. It then
shows in the Open steps report and blocks Verify until the file is posted with the switch on or
the user marks it as left out on purpose. Small addition to phase 21c.

### C6. Shares of three or more (confirmed, medium)

**What happens.** A leg whose partner names a third reservation is reported and not joined
(`go/internal/orchestrator/share.go:99-102`). Each leg is its own reservation and takes its own
room in inventory, so Availability balance shows one room too many sold per extra leg.

**Proposed resolution.** Group the legs by following the share codes, take the rated leg as the
main one, and join every other leg to it with the combine already used for pairs. It needs a V5
export with a share of three (none exists yet, as for 18d) and one UAT group after your "post".

### C7. Removed in V5 with no new message (confirmed, low)

A reservation cancelled or deleted in V5 after the export, with no new export, stays active.
Reservation tracking shows it as "Cancelled in V5 still active in OPERA Cloud" when a newer
extract is loaded. No change proposed; the cut-over checklist should say "load the last extract
and run Reservation tracking after the last export".

---

## D. Blocks

### D1. The block code is the only key (confirmed, medium)

**What happens.** The job store, the duplicate file check and the cloud search all use the V5
block code alone (`go/internal/orchestrator/plan.go:449-452`,
`go/internal/ohip/preflight.go:39-43`). The cloud search sends the code and no dates.

- Two V5 blocks with one code in different periods: the second file is "same V5 block code …
  ignored". Its block is missing and its reservations go to the first block or stay unlinked.
- OPERA Cloud already has a block with that code from another period: it is "matched". The V5
  block is not created and its reservations are linked to the old block.

Whether a hotel reuses block codes depends on the hotel (yearly events often do).

**Proposed resolution.**

1. First a count, no code: in the block export, how many codes appear more than once with
   different start dates. If none, D1 is a note in the cut-over checklist and nothing is built.
2. If some: the block key becomes code + start date (job store `SrcID` `<code>|<start>`, with the
   old key still read). The cloud search adds the block's dates (`blockStartStartDate`,
   `blockStartEndDate` are in the spec), and a hit counts only when its dates overlap the V5
   block. A reservation finds its block by code and stay dates.
3. UAT probe before building: create two blocks with one code in different months, to see
   whether OPERA Cloud allows it at all. If it refuses, a mapping of the second code is the only
   way and Check must say so.

### D2. Sub-blocks (confirmed, low)

`subAllotment` other than 0 is an error (`go/internal/transform/block.go:313`). No sample export
has one. Later phase when a sample exists; until then Check reports it.

### D3. Block fields read but not sent (confirmed, low)

| V5 field | Today | Proposal |
| --- | --- | --- |
| Block UDFs | Read, silent | Send as block UDFs if the cloud has the columns; else warn |
| `AllotPackages` (block packages) | Read, silent | Warn; send only with a working request |
| `mfBookingType` | Warning "no mapping" | New optional mapping file, or leave as warning |
| `mfChannelCode` | Read, silent | Leave out (reservations carry their own) |
| Rate override, rate guaranteed, rate protection, non-compete | Read, silent | Warn when set to 1 |
| Price viewable / printable | Read, silent | Maps to print rate / suppress rate if the spec has them: check first |
| Date protection, catering flag, remote owners | Read, silent | Leave out, one warning |
| 2 to 4 person rooms in the grid | All rooms sent as one-person | Leave: the V5 grid has one count per room type |
| V5 pickup (`mfNumberSold`) | Not sent, by decision 2026-10-20 | No change |

"Silent" is the point: a field that is left out should say so once per file, as the profile and
reservation transformers already do.

### D4. Grid waits for availability

Visible today (the block Waiting, its reservations posted without it and linked later). No change.

---

## E. AR accounts

### E1. The account is created only while the profile's file is in the run (confirmed, medium)

**What happens.** The AR step runs inside the profile's own job (`post.go:860-865`). With "Create
AR accounts" off, the profile is posted without its account and its file goes to Success. The
decision of 2026-11-12 says: to create the accounts later, put the profile files back. Nothing
lists which files those are.

**Proposed resolution.** When a profile with an AR number is posted and the AR step does not run
(switch off) or fails, record the AR step as an open job with the account number (it is not
personal data). A later post with the switch on runs every open AR step from the job store,
without the file, as the block link does: the step needs only the profile's cloud ID, the account
number and the cloud address, all read at that time. The Open steps report lists them meanwhile.

### E2. No address of the AR address type (confirmed, medium)

**What happens.** OPERA Cloud refuses an account without an address (FOF00291), so the tool does
not send it and the step fails (`post.go:998-1001`). It is found only during the post.

**Proposed resolution.** Check reports it before the post: a profile with an AR number and no
address of the type in `arAddressType`. Your decision whether the tool may then use the profile's
primary address instead (it would send that address with the AR type in the profile create).

### E3. What an AR account carries (confirmed, low)

The account gets its number, name, type (one setting for all), the profile's address, primary
e-mail and phones (`go/internal/transform/araccount.go`). Not migrated: credit limit, payment
terms, the AR contact, statement and reminder settings, and the default payment method (already a
warning). Only the first AR number of a profile is used.

**Proposed resolution.** First see what the V5 profile export holds for these (the parser does
not read them, so they would show as unknown elements in Check). Each one that exists needs a
field in a working `postAccount` request before it is sent; until then one warning per account.

### E4. AR number already on another cloud profile (confirmed, low)

The step fails with the owner named. It mostly follows from B1 (two V5 profiles merged into one).
Resolved with B1; no change of its own.

---

## F. Reservation fields read but not sent

### F1. Discount type (code confirmed, effect to verify, medium)

**What happens.** `Discount/@type` is parsed and never read; `Discount/valueNum` is always sent
as `discount.amount` (`go/internal/transform/reservation.go:508-511`). If V5 exports a percentage
discount, 10 percent becomes an amount of 10.

**Proposed resolution.** Count the discount types in the exports first. If only amounts exist:
make any other type an error, so it can never be sent wrong. If percentages exist: send them as a
percentage, after checking the field in rsv.json and one UAT row.

### F2. First rate period only (confirmed, low)

Adults, children, child ages and the charged room type are taken from the first rate period
(`:445-452`). A stay whose counts or room type change later in the stay is posted with the first
values. OPERA Cloud has one guest count per reservation, so only a warning is possible: "guest
counts change during the stay: the first period's are sent".

### F3. Commission on the reservation (confirmed, medium)

`commissionable` is always false and `commissionPaidTo` is not read (`:395`), as the original
tool did. With travel-agent commission accounts now migrated (phase 17m), an agent booking in
OPERA Cloud calculates no commission.

**Proposed resolution (your decision).** Either keep it off (commission for stays before the
cut-over is settled in V5), or set `commissionable` true when the reservation has an agent with a
commission code, which needs one UAT row to see what OPERA Cloud then does.

### F4. Other fields

| V5 field | Today | Proposal |
| --- | --- | --- |
| `mfCribs`, `mfExtraBeds` on the rate | Silent | Warn when above 0 and the reservation has no inventory item for it |
| `GuaranteeDeposit`, `PaymentDue` (amount, due date) | Silent (due date by decision) | Warn when an amount is set; deposits are the Deposit ledger utility |
| `RoomRevenues` (net rate per night) | Silent | Leave out; could later check the posted rate amounts |
| `mfcomplementaryCode` | Silent | Warn when set (`complimentary` itself is sent) |
| `guestViewable` on a comment | Silent | Send as the comment's guest-viewable flag if rsv.json has it: check first |
| `originalBookingDate`, creator, update user | Silent | Leave out: OPERA Cloud sets its own; one line in the checklist |
| Second and later cards | Only the linked or first card | Warn with the number of cards not sent |
| Fixed charge or routing changed in V5 | Step fails, hotel fixes by hand | No change (no delete operation, decisions 2026-10-31) |

### F5. Unknown XML elements (confirmed, low)

Elements the parser does not know are warnings, and warnings sit under a closed Details in Check.
A new kind of data in an export can pass unseen.

**Proposed resolution.** The Check outcome line counts them apart ("3 kinds of data in the files
are not read") with a link that opens the list. No Go change: the warnings exist.

---

## Suggested order

1. **Read-only probes and counts first** (no post): C1 search, D1 code count, F1 discount types,
   E3 fields in the export. They decide how much of the rest is needed.
2. **B1 strict comparison, tie-break, stay history and the V5 ID stamp (phase 22)**: the only finding that creates damage that cannot
   be undone (a wrong merge).
3. **C2** line on the Post card and **C5**, **E1** rows in the Open steps report: small additions
   to phase 21.
4. **B2, B3, E2, F5**: small, no decision needed.
5. **B4, B5, C3, C6, D1 (if codes repeat), F3**: each after its decision or sample.
6. **D3, E3, F4** field tables: one decision table, as phase 17n.
