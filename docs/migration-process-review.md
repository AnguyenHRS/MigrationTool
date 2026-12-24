# Migration process review (V5OC against HRSSG-UAT, Accelerator and Oracle Data Import)

Started 2026-12-22 on commit `f2b403d` plus the uncommitted phase 60a work in the tree. **In progress.**
Proof means a live HTTP answer from HRSSG-UAT (job store call log, run folder or saved read output).
A Go test runs against a fake OPERA Cloud and never counts as proof here.

## 1. Summary

**Go for a pilot on UAT. Not yet for a production cutover.** The create, update and cancel paths are careful: they search
first, read back, and never repeat a create blindly. The gaps are at the edges of a cutover.

| Before production | Why |
|---|---|
| R-01 | Two V5 guests with the same details could become one permanent cloud profile, depending on timing. **Fixed (phase 61b)** |
| F-06, R-02 | A migration can be marked complete while deposits, guest or AR balances are missing. **R-02 fixed (phase 62a), F-06 fixed (phases 62b, 62c)** |
| F-01 to F-05 | In-house guests: check-outs, changes, due-outs and the business date are not enforced. **F-01 to F-03 fixed (phase 62g); F-04 and F-05 open** |
| R-13 | The last screen before the post says that no in-house guest will be checked in. **Fixed (phase 62d)** |
| R-20 | Records on a rate that is not on sale on the business date were refused. **Fixed for reservations (phase 61a)**; blocks, stays and closings still are |
| R-21 | A definite block that gets longer in V5 gets nights without rooms, and later runs cannot repair it. **Fixed (phase 61c)** |
| R-22, R-24 | A changed commission is refused every time; a wrong AR type is reported as changed. **Fixed (phase 62e)** |
| R-23 | Definite blocks with pickups got a false warning that told the user to change the block. **Fixed (phase 61d)** |
| R-04, R-10, R-11 | Something removed in V5 (a fixed charge, a room type, a closing) stays in OPERA Cloud, and the tool does not say so. **Fixed (phase 62f): warnings** |

- **Findings:** 3 High, 9 Medium, 12 Low (section 2). Of the 24 findings of 2026-11-21, two are closed (F-06 after
  this review), six are partly closed and sixteen are open (section 5).
- **Live proof:** all 1,484 Go tests use a fake OPERA Cloud. This review ran the real operations on HRSSG-UAT, among them
  out of service, which had never been posted before (section 3).
- **Against Oracle:** the Accelerator loads configuration, V5OC loads data; they complement each other. Against Oracle's own
  Data Import, V5OC does more (matching, check-in, block pickup, updates). It lacks a named sign-off; the money check it lacked is built (phase 62c)
  (section 6).
- **Live test of this review (2026-12-22):** all batches are posted to HRSSG-UAT and read back (section 7). **46 of 50 write operations
  worked**; the other 4 are explained in section 3.
  Second runs sent nothing for finished steps. **OPERA Cloud refused two real changes:** the rooms of a longer block (R-21, repair
  proven) and a changed commission (R-22). The live test also corrected two findings that rested on a simulated cloud
  (R-04, R-05).

## 2. Findings

Severity: **High** = wrong or lost data in OPERA Cloud, or an operation that cannot work. **Medium** = a
person must notice and correct it. **Low** = clarity, upkeep or a rare case.

### R-01 High: two V5 profiles with the same details can end on one cloud profile, depending on timing

- **Rule broken:** one V5 ID belongs to one OPERA Cloud profile (phase 48, user 2026-11-29).
- **Evidence:** `go/internal/orchestrator/post.go:1182-1185` holds the lock for the search and the create
  only. The V5 ID stamp is written later, in the keywords step (`post.go:1215`), after the lock is
  released and after the AR account step. In between, the new cloud profile has no stamp, so the identity
  match of a second V5 profile accepts it (`unstamped`, `post.go:1403`).
- **Proof (fake cloud, scratchpad copy, stamp PUT of 300 ms):** the same two profiles with
  `workers=1` give 2 creates and one stamp each. With `workers=2` they give 1 create, and the cloud profile
  carries both stamps (42467 and 99999). No warning is given.
- **Effect:** two guests, or one guest entered twice in V5, are merged without anyone deciding it. Profiles
  are permanent, so it cannot be undone. The result can differ between two runs of the same files.
- **Also across runs:** when the keywords step fails, the profile stays without a stamp until the next run,
  and any profile with the same details can match it.
- **Proposed fix:** write the stamp inside the lock, right after the create; or refuse an identity match
  whose cloud ID is already the create of another V5 profile in the job store (`sharedInStore` exists).
- **Fix built (2026-12-22, phase 61b):** the second way, also for hotels without the V5 ID keyword (user). The first
  way does not help when the keywords step fails. The keyword is also never added to a profile that carries another V5 ID's.
  **Proven on HRSSG-UAT:** guests 9481211 and 9481212 with the same details, posted in one run (`20261222-150446`), became 8413664
  and 8413666 with one keyword each; the repeat (`-150510`) sent nothing for them.

### R-02 Medium: a ledger amount that changed between two uploads is shown as Done, with no warning

- **Evidence:** `go/internal/utility/deposit.go:175`, `guest.go:173`, `ar.go:168`. When the job store holds a
  done posting for the same reservation or invoice, the line is `Done`, "posted by an earlier run". The
  amount in the new CSV is not compared with the amount that was posted.
- **Effect:** the hotel uploads the deposit ledger on Monday (100.00) and again at go-live (250.00). The
  second upload says Done and 150.00 is missing in OPERA Cloud. Only `utility compare` with the printed V5
  report shows "Cloud differs", and nothing forces a user to run it.
- **Proposed fix:** compare the CSV amount with the posted amount and show a difference as an error line
  with both amounts. Do not post the difference on its own; that is the user's decision.
- **Fix built (2026-12-22, phase 62a):** as proposed, for the three ledgers, against what OPERA Cloud has now. A missing posting
  and a posted line that is now 0 in V5 are errors too. The tool never posts the difference (user).
- **Fix proven live (HRSSG-UAT, reads only):** the unchanged ledgers are all Done; changed copies name both amounts (deposit
  1.00 / 2.50, guest 2.00 / 3.00, AR 1.00 / 1.75), copies with 0 as well.
- **Not proven:** the postings of a guest who has checked out (the user skipped this test). If OPERA Cloud does not return them, a
  correct line shows an error; nothing is posted.

### R-03 Medium: a room set once to a status is not set to it again in a later upload

- **Evidence:** `go/internal/utility/roomstatus.go`, `checkRoom`; `go/internal/cli/utility.go`, `check` ("never sent
  again, even when the hotel changed it since"). The rule is deliberate in the code, but no row in
  `docs/decisions.md` was found that asks for it.
- **Effect:** room 101 is loaded as Clean in a rehearsal, becomes Dirty, and the go-live file says Clean.
  The tool has just read Dirty from OPERA Cloud, but answers Done, "set to Clean by an earlier run".
- **Proven live (run `20261222-112956`):** room 0109 was set to dirty, later to inspected, both by the tool. The next upload
  with dirty answered Done, "set to Dirty by an earlier run", and sent nothing. The room is still Inspected.
- **Proposed fix:** decide on the status OPERA Cloud has now. If a hotel change must be protected, show a
  warning with both statuses instead of Done.
- **Fix built (2026-12-24, phase 62h):** the warning, not a second post (user, Q1). Checked on HRSSG-UAT, reads only: room 0109 (run `20261224-110403`).

### R-04 Medium: some values removed in V5 stay in OPERA Cloud after an update, and nothing says so

- **Corrected by the live test:** OPERA Cloud **clears** a VIP status that the update leaves out. Guest 8412802 had
  VIP1; the update of run `20261222-111117` sent the guest details without a VIP status, and the read-back has none.
  The first version of this finding said the VIP status stays; that came from a simulated cloud and was wrong.
- **The other side of it, not proven:** if the hotel sets a VIP status in OPERA Cloud that V5 does not have, the next
  update may clear it. Nationality, restriction and UDF values were not tested.
- **A removed fixed charge stays (proven live):** 8481201 had a fixed charge of 25.00; the newer export has none.
  OPERA Cloud still holds the charge, and the tool says nothing: the step ends at once when the export has no charge
  (`go/internal/orchestrator/fixedcharge.go`, `len(body.FixedCharges) == 0`). The guest would be charged.
- **Not affected:** keywords, preferences and negotiated rates are deleted (proven live). Addresses, phones, e-mails,
  notes, memberships and documents give a warning.
- **Proposed fix:** read the fixed charges also when the export has none, and warn for each one V5 no longer has.
  Test the restriction and the nationality on UAT the same way before changing the profile update.
- **Fix built (2026-12-23, phase 62f):** a removed charge is a warning. Also found: a charge added or changed alone was never seen
  (the file went to Success). Both are handled now. Proven on HRSSG-UAT (runs `20261223-164530` and `-164536`). Routing
  instructions may have the same gap: not tested.

### R-05 Low: a room taken off a reservation in V5 is still sent

- **Evidence:** `go/internal/transform/reservation_update.go`, `mergeRoomStay`: a V5 night without a room gets the
  room the cloud has. This is meant for joining share legs, but it applies to every reservation.
- **Live result:** 8481204 had room 0111 (DXKB); V5 now has DXTB without a room. The request held `roomType DXTB` with
  `roomId 0111` (run `20261222-111117`). OPERA Cloud accepted it and **dropped the room**, which is what V5 wants. This
  finding was Medium before the test.
- **Still open:** with the same room type the old room probably stays, because the request names it. Not tested.
- **Proposed fix:** keep the cloud room only for a joining share leg, or when the room type is unchanged and with
  a warning.

### R-06 Low: test suites pass only when split

- `go build`, `go vet`: no error. `gofmt -l` lists 20 files, only because of Windows line endings
  (`core.autocrlf=true`); none has a format error. Frontend type check and 36 tests: pass.
- `go test ./...` as one command fails: `orchestrator` and `transform` pass Go's 10-minute limit when all
  packages run together. Split into seven parts they all pass:
  orchestrator 412 tests (4 parts, 215–388 s), transform 257 tests (3 parts, 257–283 s), 0 failed, 0 skipped.
- `TestRetryNoRepeat/dropped_marked` failed once under that load and passed 5 of 5 alone: a test timing limit.
- `TestRealDoc` fails: `docs/ohip-operations.md` now lists 130 operations in 19 specs, the test expects 113 in
  17. This is the uncommitted phase 60a work, to be fixed there.

### R-07 Low: calls for room status and out of order name no record in the call log

- `SetRoomStatus` and `SetOutOfOrder` are called without `store.WithJob`, so their call log rows cannot be traced
  to a room. Every other write names its record.

### R-08 Low: a block that is locked is a failure, a reservation that is locked is tried again

- Block create, grid and status treat "Record is locked" as a definite refusal. Reservations, links and check-in
  wait and retry (`isLocked`). The block is tried again only in the next run.

### R-09 Low: a rejected access token stays in use

- `go/internal/auth/token.go` keeps a token until its time is over and has no way to drop it. If OPERA Cloud
  answers 401 to a token that should still be valid, every call fails until the breaker stops the run after 5
  failures in a row. The records of those calls are marked failed and are sent again in the next run.
- **Proposed fix:** on a 401, drop the token and try once with a new one.

### R-10 Medium: a room type or night removed from a V5 block grid stays in the OPERA Cloud block

- **Evidence:** `gridDiff` (`go/internal/orchestrator/block.go:690`) compares only the room types and nights V5
  sends. It is used for the create (`block.go:529`, `:597`), the update (`block_update.go:406`) and the
  read-back (`block_update.go:180`). A room type the cloud holds and V5 no longer sends is never seen, so
  there is no change and no warning. The rate comparison works the same way.
- **Effect:** V5 releases 5 suites from a block by removing the room type. OPERA Cloud keeps the 5 suites blocked.
- **Not known:** whether V5 sends a removed room type as a row with 0 rooms (then it works) or leaves it out.
  A V5 export of such a block settles it (section 8, Q3).
- **Proposed fix:** warn when the cloud grid holds rooms on a type or night that V5 does not send.
- **Fix built (2026-12-23, phase 62f):** as proposed. Proven on HRSSG-UAT (run `20261223-162725`): a night left out of RVA100527X is
  named. Q3 is still open: how V5 exports a removed room type.

### R-11 Medium: a rate or block reopened in V5 after the first load stays closed in OPERA Cloud

- **Evidence:** an opening without an earlier closing in the same export is set aside with "OPERA Cloud is not
  cleared" (`go/internal/transform/restriction.go:277`). The post counts it as `noEffect` and the file goes to Success
  (`restriction_post.go:127-138`); no problem line is shown.
- The rule never to clear a restriction was approved to protect the hotel's own closings (decisions.md
  2026-10-25). The gap is that the job store knows which closings **the tool itself** posted, and still says nothing.
- **Effect:** a rate the hotel sells again in V5 cannot be sold in OPERA Cloud, and nobody is told.
- **Proposed fix:** warn when an opening covers dates of a closing the job store shows as posted by the tool.
- **Fix built (2026-12-23, phase 62f):** as proposed, after reading OPERA Cloud. Proven on HRSSG-UAT (run `20261223-162736`).

### R-12 Low: a restriction is marked done on the HTTP answer alone

- `restriction_post.go:334` marks the job done on a 2xx. Every other create is read back, because on UAT "a 2xx
  alone is not proof". The matching read (`getRestrictionsByDateRange`) is already in the code.

### R-13 Medium: Step 4 Review counts every in-house guest as "stays Reserved"

- **Evidence:** `post --dry-run` uses the offline input (`go/internal/cli/post.go:82`), which has no business date.
  `countReservation` compares the arrival with that empty date (`operations.go:93`), so `checkIns.planned` is
  always 0 and every in-house guest is counted as `otherDate`. `docs/cli-contract.md` promises the planned count.
- **Proof:** dry run `20261222-*` of this review: one in-house reservation arriving on the business date of UAT
  (2025-11-21) gives `planned: 0, otherDate: 1`. The app runs the same command (`ui/app.go:1039`) and shows
  "0 to check in · 1 arrive on another date and stay Reserved" (`PostOptions.tsx:34`).
- **Also:** without the date the dry run does not move an earlier in-house arrival to the business date, does not
  turn a due-out into a day use, and does not refuse a past arrival. Its request files differ from what the post sends.
- **Effect:** the last screen before the live post is wrong for exactly the records that matter most at cutover.
- **Proposed fix:** read the business date (one GET, as `validate` does) before the dry run plans.
- **Fix built (2026-12-23, phase 62d):** as proposed. **Checked on HRSSG-UAT, reads only:** three in-house copies arriving 20, 21
  and 22 Nov on business date 2025-11-21 gave `planned: 2, otherDate: 1` (before: 0 and 3).

### R-14 Low: a closing on a rate that is new in the same folder is refused, and it holds back every closing

- **Evidence:** rate codes of restrictions are checked against the cloud list loaded before the post. In this
  review's batch B the rate RVWTEST and a closing on it were in one folder: the closing was an error, and by the
  replay rule the other closing was not sent either.
- **Effect:** the user must post the rates, load the cloud lists again and post the closings. No message says so.
  It works only when the rate is already on sale (R-20).
- **Proposed fix:** count a rate created or planned in the same run as known, or say "load the cloud lists again".

### R-15 Low: the HRSSG-UAT folder cannot post blocks, closings or ledgers as it is

- `mapping/ReservationTypeToBlockStatus.json` is empty (GPRO/GTEN/GDEF were agreed on 2026-11-19), and so are
  `RestrictionCodesMapping.json` and the SHARE rate. `migrationPaymentMethod` DBF is not a payment method in
  OPERA Cloud (`settings check`, exit 1). `commissionBankAccount` is not set, so no commission is sent.
- This review used its own copies in `runs/review-20261222/`. The hotel folder was not changed.

### R-16 Low: OPERA's error text is stored as it comes

- `store.Scrub` hides card-like numbers and cuts the length. A guest name in an OPERA error stays in `last_error`,
  the call log and the reports. The hard rules forbid only card data, so this is a privacy choice for you.

### R-17 Low: the call log does not name the OPERA Cloud host

- `HttpRequest.EndPoint` holds the path only. When a job store has been used against UAT and production, or was
  copied, the log cannot prove which system answered. One column would do.

### R-18 Low: Oracle's gateway limits are met by waiting, not by planning

- Oracle allows 50 requests a second per gateway (burst 100) and answers 429 above it. The tool retries a 429 and
  has at most 16 workers, but it has no limit of its own. Two hotels loading at the same time on one gateway
  can slow each other.
- Most bodies may be 100 KB (2 MB for a listed few, such as `postReservation` and `putBlockAllocation`). The tool does
  not check the size, so a too large body would show as a refused call. None was seen on UAT.

### R-19 Low: smaller points seen while reading

| Where | What |
|---|---|
| `transform/reservation_update.go:511-525` | An update sends payment methods only when a method code differs. A changed card number or expiry date in V5 is neither sent nor reported |
| `utility/guest.go:246` | The guest ledger read-back adds absolute amounts. A posting with the wrong sign in OPERA Cloud would pass |
| `orchestrator/post.go:1655` | When an AR number changes, the old account is deleted before the new one is created. If the create then fails, the company has no AR account until the next run |
| `orchestrator` (blocks) | Blocks posted at the same time each check house availability alone. Two that fit alone may not fit together; OPERA Cloud then refuses one |
| `rtp.postPackage` | OPERA Cloud fills the time after the last V5 price period by itself: package RVWBF was sent for 2027 only and came back with a second schedule, 2028-01-01 to 2037-01-01, at price 0. The tool does not say so. Whether OPERA Cloud then posts the package at 0 is not proven |
| `csh.postBillingPayment` | `PostPayment` (`ohip/ledger.go:128`) has no caller. The guest ledger sends a credit as a negative charge, which OPERA Cloud accepted (−1.00 on window 2) |
| `crm.changeMembership` | Listed in `docs/ohip-operations.md`, but no code calls it |
| `crm.getStayRecordDetail` | The tool's own call has never succeeded on UAT (one call, HTTP 400, ID "v1"). This review read stay 776520 with it (HTTP 200), so the operation works; the tool's call still needs a live run |

### R-20 High: a rate that is not on sale on the business date counts as unknown, so its records cannot be posted

- **Evidence:** the cloud list of rates comes from `getRatePlansLOV` (`catalogue.go:95`). OPERA Cloud leaves out every
  rate outside its sell period. On HRSSG-UAT, `getRatePlans` with `includeInactive=true` returns 97 rates and the list 76
  (without that parameter `getRatePlans` returns the same 76). All 21 missing rates
  were read one by one: 15 had ended and 6 had not started on the business date 2025-11-21.
- **No way around it in the mapping:** an explicit entry is refused too, because the target must be in the same list
  (`transform/resolve.go:52`).
- **Proof:** rate RVWTEST was created by this review and exists in OPERA Cloud (on sale from 2026-01-01). A reservation
  with that rate gives an error in `validate`: "no mapping and not in the cloud catalogue". With an explicit entry
  the error stays, and `mapping check` reports "cloud code not in the cloud list ratePlans".
- **Effect:** the rate code is an error for reservations (`reservation.go:912`), blocks (`block.go:592`), stays
  (`stay.go:186`) and closings (`restriction.go:375`); a negotiated rate is left out with a warning
  (`negotiated.go:67`). A guest booked on a promotion that has since ended is a normal case, and the rates of past stays
  have often ended. One closing on such a rate holds back **every** closing of the hotel (replay rule).
  The message sends the user to the mapping, which cannot solve it.
- **Good:** nothing wrong is sent. The record is refused before the post.
- **OPERA Cloud accepts what the tool refuses (proven live):** two hand-made requests (each approved by the user) created
  reservations for 20–22 Sep 2027 with a fixed rate of 200. The body was the tool's own, with another rate. The business date
  is 2025-11-21. Both were read back with the rate and 200 on both nights.

  | Rate | Sell period | Result |
  |---|---|---|
  | RVWTEST | Not started: from 2026-01-01 | HTTP 201, reservation 1092956 |
  | TESTSPA | Ended: 2025-03-01 to 2025-03-31, no price schedule at all | HTTP 201, reservation 1092493 |

  The tool always sends `fixedRate: true` (`reservation.go:815`), so the tests match what it posts. Not tested: an update
  (`putReservation`), a share or a check-in on such a rate; blocks, stays and closings.
- **Proposed fix:** also read `getRatePlans` with `includeInactive=true`, keep the extra rates in a list of their own, and for
  reservations give a warning, not an error: "exists, but not on sale on the business date". Blocks, stays and closings keep
  the error, with the right reason, until each is tested on UAT.
- **Fix built (2026-12-22, phase 61a, committed):** as proposed. Checked with reads on HRSSG-UAT (76 + 21 rates) and PDXSIN-UAT
  (439 + 1). **Proven through the tool on HRSSG-UAT:** reservation 8481296 on TESTSPA created (run `20261222-130131`, HTTP 201,
  1092505), repeated without a write (`-130140`), and updated from 150 to 160 a night (`-130200`, HTTP 200); read back. A share
  and a check-in on such a rate are still not tested.

### R-21 High: a longer block past its start status gets new nights without rooms, and no later run can repair it

- **Live result (run `20261222-111117`):** block RVA100527X (DEF) went from 4 to 5 nights. OPERA Cloud accepted the new
  end date and the new rate, then refused the rooms of the new night: "Grid type INITIAL is not allowed for block status
  O and allocation class REGULAR_BOOKING" (BLK00062). The night of 14 May 2027 has **0 rooms** and the rate plan's
  own rate (100 for one guest) instead of the V5 rate of 155.
- **It worked before:** the same request was accepted on DEF blocks on 2026-12-10 (phase 59j). What changed in OPERA Cloud is
  not known. The block status list is the same as in the hotel's earlier snapshot.
- **The next run makes it worse (run `20261222-111431`):** the cloud end date is already right, so the new night counts as
  one the block always had. Its rate differs, the rates step is already done, and the tool stops with "done -> inflight:
  status transition not allowed" (`block_update.go:298-304`). It reports "outcome unknown; sent again on the next run",
  sends one `putBlock` each time and never gets further.
- **Effect:** reservations for the new night cannot be picked up. The hotel must open the rooms by hand.
- **Repair proven live:** one hand-made request with only `RATES` and `ACTUAL` for 14 May 2027 was accepted (HTTP 200, approved
  by the user). The night now has 3 rooms at 155, and `getBlockAvailability` shows 3 rooms left. A reservation on that night was
  not tried.
- **Proposed fix:** (1) send `ACTUAL` without `INITIAL` for new nights past the start status; (2) do it also on a later run
  when the night is empty in OPERA Cloud; (3) let the rates step start again when the rates still differ.
- **Pickup proven live (run `20261222-152636`):** reservation 8481297 was accepted in the block on 14 May 2027. The night then
  shows 1 room picked up and 2 left.
- **Fix built (2026-12-22, phase 61c):** as proposed, but `INITIAL` is still tried first, for hotels where OPERA Cloud takes it. A
  shorter definite block used the same refused request; it now sends its 0 rooms as `ACTUAL`. Limit: OPERA Cloud's Original
  figure stays 0 on nights opened with `ACTUAL` alone.
- **Fix proven live (2026-12-22, runs `20261222-161133` to `-161307`):** the block was made longer, and its new night got 3 rooms at
  155. The old program then left the next night without rooms and recorded the update as done; the new one repaired it on the
  unchanged file. The block was made shorter again, and a repeat sent nothing for it.

### R-22 Medium: a changed commission code is refused for an account the tool created itself

- **Live result (runs `20261222-111117` and `-111431`):** the agent's code changed from 10P to 15P. `setProfileCommissionAccount`
  answered HTTP 400, "Profile commission account not found.", although `getProfileCommissionAccount` returns the account
  that the tool had added earlier the same day. The agent keeps 10P.
- **Never worked on such an account:** its only success (2026-11-05) was on an account added by hand in OPERA Cloud. The change
  sends the bank account type `BankAccount`; the create sends `BankAccountId`, and OPERA Cloud returns that too. Whether
  this is the cause is not proven.
- **Effect:** the error is shown, and tried again on every run without success. Someone must change the code by hand.
- **Proposed fix:** delete the account and add it with the new code. Both requests have worked live (2026-12-07, and the
  delete again in run `20261222-112819`), and the tool already does this when the bank account changes.

- **Fix built (2026-12-23, phase 62e):** delete, then add. Proven on HRSSG-UAT (runs `20261223-105416` and `-105445`): 10P added, then
  changed to 15P and read back.

### R-23 Medium: false warning "room grid changed in V5" on every block with picked-up reservations

- **Evidence:** the grid check compares the V5 rooms with `getBlockAvailability` (`preflight.go:278`), which returns the
  rooms **left**, not the rooms in the block.
- **Live result:** V5 and OPERA Cloud both hold 3 rooms a night for RVA100527X, and 2 are picked up. The warning says
  "2027-05-10 DXKB: 1, grid 3 ... set the grid in OPERA Cloud".
- **Effect:** nothing wrong is sent past the start status, but a user who follows the advice changes a block that is right.
  Definite blocks usually have pickups, so real grid changes are lost among false ones.
- **Proposed fix:** compare with the block's own grid (`getBlock`), which the tool already reads. Not with Initial alone: it stays
  0 on nights opened with `ACTUAL` (R-21). Which figure to use needs a check on UAT first.
- **Fix built (2026-12-22, phase 61d):** V5 is compared with the `Actual` figure of `getBlock`. The saved UAT reads show that it is
  the rooms in the block in every case: with pickups, on nights opened with `ACTUAL` alone, and in status INQ. A night where V5
  has fewer rooms than are picked up counts as equal once the block is down to the pickup.
- **Second place with the same cause:** a definite block found by its code, with pickups, was sent a grid it did not need and then
  failed. Fixed too; seen with the fake cloud only, not live.
- **Fix proven live (runs `20261222-170245` to `-172545`):** only the name changed, no grid warning; 4 rooms in V5 on 10 and 12 May
  gave a warning with exactly these two nights and no rooms were sent; back to 3 rooms, no warning; a repeat sent nothing for the
  block. Not proven: an elastic block with more rooms picked up than blocked.

### R-24 Medium: an AR type that the hotel does not have is reported as "Changed", but OPERA Cloud ignores it

- **Live result (run `20261222-112959`):** `ar-type` sent type CITY for account RVW1223. OPERA Cloud answered HTTP 200, set the credit
  limit to 1500 and **kept type DFT**. The tool reported "Changed", and "Done" on the second run. CITY is not one of the eight
  AR types of HRSSG (COM, CRE, DFT, EMP, OTH, OWNER, TA, TRA).
- **Decision to correct:** `docs/decisions.md` 2026-11-27, point (4), says that OPERA refuses an unknown type. It does not.
- **Why nobody sees it:** the read-back of these updates was removed on 2026-12-01 (phase 55a), and the check does not know the
  list. CITY is also the example in the tool's own CSV template.
- **Proposed fix:** check the type against `lov/v1/listOfValues/hotels/{hotelId}/arAccountTypes` (read by this review,
  HTTP 200) and change the example in the template.
- **Fix built (2026-12-23, phase 62e):** `ar-type` refuses a type that is not in the hotel's list, and the template example is COM.
  Proven on HRSSG-UAT (run `20261223-105508`): CITY refused without a request, COM changed and read back.

## 3. Operation matrix

One row per operation of `docs/ohip-operations.md`: **130 operations, 50 of them write.** The calls come from
14,206 different calls to hotel HRSSG in the job stores on this PC.

- **Last live success** = date, run and HTTP status in the call log. It proves that OPERA Cloud answered, not that every
  field was right; the read-back does that.
- **Code changed** = the client function was changed after that success (date of the change).
- **This review** = what this review proved itself. `catalogue snapshot`, `ping` and the other names are read-only commands
  run on 2026-12-22.
- **Writes without any success in the call log:** deleteGlobalPreference, changeMembership, postOutOfServiceRooms. `deleteGlobalPreference` was proven once by a probe
  outside the job store (its template, 2026-12-07).
- **Writes that succeeded only once:** deletePreference, postStayRecord, deleteAccount, postAccountComment, postReservationLinks, deleteNegotiatedRates, putPackage, postBlockRestriction, putRoomRelatedStatus, postOutOfOrderRooms, postDepositPayment, postBillingPayment.

| Spec | Operation | Method | Fake test | Last live success | OK / refused | Code changed | This review |
|---|---|---|---|---|---|---|---|
| crm | getProfiles | GET | yes | 2026-12-11, 20261211-155421, HTTP 200 | 588 / 0 |  | **proven**, run 20261222-104822, HTTP 200 (6 calls) |
| crm | postProfile | POST | yes | 2026-12-11, 20261211-155421, HTTP 201 | 317 / 2 |  | **proven**, run 20261222-104822, HTTP 201 (2 calls) |
| crm | postCompanyProfile | POST | yes | 2026-12-07, 20261207-125620, HTTP 201 | 76 / 0 |  | **proven**, run 20261222-104822, HTTP 201 |
| crm | getProfile | GET | yes | 2026-12-11, 20261211-155421, HTTP 200 | 504 / 0 |  | **proven**, run 20261222-104822, HTTP 200 (28 calls) |
| crm | putProfile | PUT | yes | 2026-12-11, 20261211-155421, HTTP 200 | 195 / 2 |  | **proven**, run 20261222-104822, HTTP 200 (10 calls) |
| crm | postPreference | POST | yes | 2026-12-07, 20261207-123452, HTTP 201 | 17 / 0 |  | **proven**, run 20261222-104822, HTTP 201 (2 calls) |
| crm | deletePreference | DELETE | yes | 2026-12-07, 20261207-123634, HTTP 200 | 1 / 0 |  | **proven**, run 20261222-111117, HTTP 200 |
| crm | deleteGlobalPreference | DELETE | yes | never | 0 / 0 |  | **proven**, run 20261222-111117, HTTP 200 |
| crm | changeProfileCashieringDetails | PUT | yes | 2026-12-07, 20261207-123634, HTTP 200 | 5 / 0 |  | **proven**, run 20261222-104822, HTTP 200 (2 calls) |
| crm | getCashieringDetails | GET | yes | 2026-12-07, 20261207-123634, HTTP 200 | 8 / 0 |  | **proven**, run 20261222-104822, HTTP 200 (4 calls) |
| crm | postProfileCommissionAccount | POST | yes | 2026-12-07, 20261207-125620, HTTP 201 | 3 / 2 |  | **proven**, run 20261222-104822, HTTP 201 |
| crm | setProfileCommissionAccount | PUT | yes | 2026-11-05, 20261105-150159, HTTP 200 | 2 / 2 | 2026-11-23 | refused twice, runs 20261222-111117 and -111431, HTTP 400: account not found (R-22); no longer called (phase 62e) |
| crm | deleteProfileCommissionAccount | DELETE | yes | 2026-12-07, 20261207-135550, HTTP 200 | 2 / 4 |  | **proven**, run 20261222-112819, HTTP 200 |
| crm | getProfileCommissionAccount | GET | yes | 2026-12-07, 20261207-135550, HTTP 200 | 23 / 0 |  | **proven**, run 20261222-104822, HTTP 200 (5 calls) |
| crm | getProfileRelationships | GET | yes | 2026-11-14, 20261114-220104, HTTP 200 | 8 / 0 |  | **proven**, run 20261222-104822, HTTP 204 (3 calls) |
| crm | postProfileRelationship | POST | yes | 2026-11-14, 20261114-220035, HTTP 201 | 3 / 0 | 2026-11-23 | **proven**, run 20261222-104822, HTTP 201 (2 calls) |
| crm | postStayRecord | POST | yes | 2026-10-24, 20261024-214553, HTTP 201 | 1 / 0 | 2026-11-23 | **proven**, run 20261222-104941, HTTP 201 |
| crm | getStayRecordDetail | GET | yes | never | 0 / 1 |  | **proven**, read-back of stay 776520, HTTP 200 (its first success) |
| crm | getProfileStatistics | GET | yes | 2026-10-24, 20261024-214553, HTTP 200 | 1 / 0 |  | **proven**, run 20261222-104941, HTTP 200 (2 calls) |
| crm | changeMembership | PUT | yes | never | 0 / 0 |  | not proven: no caller |
| ars | getAccounts | GET | yes | 2026-12-07, 20261207-123634, HTTP 200 | 33 / 0 |  | **proven**, run 20261222-104822, HTTP 200 (8 calls) |
| ars | postAccount | POST | yes | 2026-12-07, 20261207-123634, HTTP 201 | 14 / 0 |  | **proven**, run 20261222-104822, HTTP 201 (2 calls) |
| ars | getAccount | GET | yes | 2026-11-27, 20261127-185953, HTTP 200 | 15 / 0 |  | **proven**, read-back of AR account RVW1222, HTTP 200 |
| ars | putAccount | PUT | yes | 2026-11-27, 20261127-185953, HTTP 200 | 2 / 0 |  | **proven** for the credit limit, run 20261222-112959, HTTP 200. An unknown AR type is ignored without an error (R-24) |
| ars | deleteAccount | DELETE | yes | 2026-12-07, 20261207-123634, HTTP 200 | 1 / 0 |  | **proven**, run 20261222-112819, HTTP 200 |
| ars | postAccountComment | POST | yes | 2026-11-27, 20261127-182155, HTTP 201 | 1 / 0 |  | **proven**, run 20261222-113002, HTTP 201 |
| rsv | postReservation | POST | yes | 2026-12-11, 20261211-155421, HTTP 201 | 201 / 16 |  | **proven**, run 20261222-104941, HTTP 201 (5 calls) |
| rsv | getReservation | GET | yes | 2026-12-11, 20261211-161513, HTTP 200 | 696 / 0 |  | **proven**, run 20261222-104822, HTTP 200 (90 calls) |
| rsv | getHotelReservations | GET | yes | 2026-12-11, 20261211-155421, HTTP 200 | 287 / 0 |  | **proven**, run 20261222-104941, HTTP 200 (5 calls) |
| rsv | putReservation | PUT | yes | 2026-12-11, 20261211-161513, HTTP 200 | 75 / 51 |  | **proven**, run 20261222-111117, HTTP 200 (11 calls) |
| rsv | postReservationLinks | POST | yes | 2026-11-14, 20261114-220030, HTTP 201 | 1 / 0 | 2026-11-23 | **proven**, run 20261222-113034, HTTP 201 |
| blk | postBlock | POST | yes | 2026-12-11, 20261211-130700, HTTP 201 | 33 / 0 |  | **proven**, run 20261222-104907, HTTP 201 (2 calls) |
| blk | putBlockStatus | PUT | yes | 2026-12-11, 20261211-130700, HTTP 200 | 37 / 1 |  | **proven**, run 20261222-104907, HTTP 200 (3 calls) |
| blk | putBlockAllocation | PUT | yes | 2026-12-11, 20261211-131913, HTTP 200 | 38 / 0 |  | **proven**, run 20261222-104907, HTTP 200. INITIAL refused for a new night of a DEF block (R-21); ACTUAL alone accepted, also from the tool (61c) |
| blk | putBlock | PUT | yes | 2026-12-11, 20261211-131913, HTTP 200 | 10 / 0 |  | **proven**, run 20261222-111117, HTTP 200 (5 calls) |
| blk | putBlockShift | PUT | yes | 2026-12-11, 20261211-103220, HTTP 200 | 4 / 3 |  | **proven**, run 20261222-111117, HTTP 200 |
| blk | getBlock | GET | yes | 2026-12-11, 20261211-131913, HTTP 200 | 107 / 0 |  | **proven**, run 20261222-104907, HTTP 200 (23 calls) |
| rtp | getRatePlan | GET | yes | 2026-11-26, 20261126-175101, HTTP 200 | 18 / 0 |  | **proven**, run 20261222-104907, HTTP 200 (5 calls) |
| rtp | postRatePlan | POST | yes | 2026-11-26, 20261126-175101, HTTP 201 | 2 / 3 |  | **proven**, run 20261222-104907, HTTP 201 |
| rtp | getRatePlanSchedules | GET | yes | 2026-11-03, 20261103-174235, HTTP 200 | 10 / 0 | 2026-11-26 | **proven**, run 20261222-111117, HTTP 200 (3 calls) |
| rtp | postRatePlanSchedules | POST | yes | 2026-11-26, 20261126-175101, HTTP 201 | 2 / 0 |  | **proven**, run 20261222-104907, HTTP 201 (2 calls) |
| rtp | putRatePlan | PUT | yes | 2026-11-03, 20261103-174152, HTTP 200 | 4 / 0 | 2026-11-23 | **proven**, run 20261222-111117, HTTP 200 |
| rtp | putRatePlanSchedules | PUT | yes | 2026-11-03, 20261103-174152, HTTP 200 | 4 / 0 | 2026-11-23 | **proven**, run 20261222-111117, HTTP 200 |
| rtp | postNegotiatedRates | POST | yes | 2026-12-07, 20261207-123634, HTTP 201 | 15 / 20 |  | **proven**, run 20261222-104822, HTTP 201 (3 calls) |
| rtp | getNegotiatedRatesForGivenProfile | GET | yes | 2026-12-07, 20261207-123634, HTTP 200 | 51 / 0 |  | **proven**, run 20261222-104822, HTTP 200 (5 calls) |
| rtp | deleteNegotiatedRates | DELETE | yes | 2026-12-07, 20261207-123634, HTTP 200 | 1 / 0 |  | **proven**, run 20261222-111117, HTTP 200 |
| rtp | getPackage | GET | yes | 2026-11-03, 20261103-192728, HTTP 200 | 4 / 0 |  | **proven**, run 20261222-104907, HTTP 200 (3 calls) |
| rtp | postPackage | POST | yes | 2026-10-25, 20261025-205945, HTTP 201 | 2 / 0 | 2026-11-23 | **proven**, run 20261222-104907, HTTP 201 |
| rtp | putPackage | PUT | yes | 2026-11-03, 20261103-192617, HTTP 200 | 1 / 0 | 2026-11-23 | **proven**, run 20261222-111117, HTTP 200 |
| csh | putRoutingInstructions | PUT | yes | 2026-11-17, 20261117-132948, HTTP 200 | 7 / 4 | 2026-11-23 | **proven**, run 20261222-104941, HTTP 200 (2 calls) |
| csh | postFixedCharges | POST | yes | 2026-11-28, 20261128-170136, HTTP 201 | 5 / 1 |  | **proven**, run 20261222-104941, HTTP 201 (2 calls) |
| csh | getFixedCharges | GET | yes | 2026-12-01, 20261201-182959, HTTP 200 | 12 / 1 |  | **proven**, run 20261222-104941, HTTP 200 (2 calls) |
| par | postRestriction | POST | yes | 2026-10-25, 20261025-200022, HTTP 201 | 3 / 0 | 2026-11-23 | **proven**, run 20261222-111058, HTTP 201 |
| par | getRestrictionsByDateRange | GET | yes | 2026-10-25, 20261025-200022, HTTP 200 | 4 / 0 |  | **proven**, run 20261222-111058, HTTP 200 |
| blk | postBlockRestriction | POST | yes | 2026-10-25, 20261025-193858, HTTP 201 | 1 / 0 | 2026-11-23 | **proven**, run 20261222-111058, HTTP 201 |
| blk | getBlockRestrictions | GET | yes | 2026-10-25, 20261025-193858, HTTP 200 | 1 / 0 | 2026-11-23 | **proven**, run 20261222-111058, HTTP 200 |
| blk | getBlocks | GET | yes | 2026-12-11, 20261211-130700, HTTP 200 | 97 / 0 |  | **proven**, run 20261222-104907, HTTP 200 (6 calls) |
| blk | getBlockAvailability | GET | yes | 2026-12-11, 20261211-131913, HTTP 200 | 75 / 0 |  | **proven**, run 20261222-104907, HTTP 200 (7 calls). Not called since phase 61d (R-23) |
| inv | getInventoryStatistics | GET | yes | 2026-12-11, 20261211-130700, HTTP 200 | 98 / 0 |  | **proven**, run 20261222-104907, HTTP 200 (4 calls) |
| inv | getItemInventory | GET | yes | 2026-11-14, 20261114-124531, HTTP 200 | 73 / 0 |  | not reached: no test reservation holds an inventory item |
| fof | postRoomAssignment | POST | yes | 2026-11-28, 20261128-145324, HTTP 201 | 3 / 2 |  | not reached: a room in the first export goes with postReservation |
| fof | postCheckIn | POST | yes | 2026-11-28, 20261128-150316, HTTP 201 | 5 / 7 |  | **proven**, run 20261222-112914, HTTP 201, room Inspected. Refused twice before: room dirty, then clean |
| rsv | postCombineShareReservations | POST | yes | 2026-12-11, 20261211-155421, HTTP 201 | 25 / 2 |  | **proven**, run 20261222-104941, HTTP 201 (2 calls) |
| rsv | deleteShareReservation | DELETE | yes | 2026-12-05, 20261205-215554, HTTP 200 | 9 / 4 |  | **proven**, run 20261222-111117, HTTP 200 |
| rsv | postCancelReservation | POST | yes | 2026-12-08, 20261208-160700, HTTP 201 | 11 / 1 |  | **proven**, run 20261222-111117, HTTP 201 (2 calls) |
| rsv | putReinstateReservation | PUT | yes | 2026-12-08, 20261208-161450, HTTP 200 | 2 / 0 |  | **proven**, run 20261222-112819, HTTP 200 |
| hsk | getHousekeepingOverview | GET | yes | 2026-12-01, 20261201-111313, HTTP 200 | 24 / 0 |  | **proven**, run 20261222-111216, HTTP 200 (16 calls) |
| hsk | putRoomRelatedStatus | PUT | yes | 2026-10-26, 20261026-140831, HTTP 200 | 1 / 0 | 2026-11-23 | **proven**, run 20261222-111216, HTTP 200 (3 calls) |
| hsk | getOutOfOrderRooms | GET | yes | 2026-10-26, 20261026-153819, HTTP 200 | 3 / 0 |  | **proven**, run 20261222-111240, HTTP 200 (2 calls) |
| hsk | getOutOfServiceRooms | GET | yes | 2026-10-26, 20261026-153819, HTTP 200 | 2 / 0 |  | **proven**, run 20261222-111240, HTTP 200 (2 calls) |
| hsk | postOutOfOrderRooms | POST | yes | 2026-10-26, 20261026-153801, HTTP 201 | 1 / 0 | 2026-11-23 | **proven**, run 20261222-111240, HTTP 201 |
| hsk | postOutOfServiceRooms | POST | yes | never | 0 / 0 |  | **proven**, run 20261222-111240, HTTP 201 |
| csh | postDepositPayment | POST | yes | 2026-10-26, 20261026-165759, HTTP 201 | 1 / 1 | 2026-11-23 | **proven**, run 20261222-111248, HTTP 201 |
| csh | postBillingCharges | POST | yes | 2026-12-01, 20261201-111255, HTTP 201 | 3 / 3 |  | **proven**, run 20261222-112943, HTTP 201 (2 calls) |
| csh | postBillingPayment | POST | yes | 2026-10-26, 20261026-173559, HTTP 201 | 1 / 0 | 2026-11-23 | not proven: no caller. The guest ledger sends a credit as a negative charge |
| csh | getGuestsTransactions | GET | yes | 2026-12-01, 20261201-111255, HTTP 200 | 12 / 0 |  | **proven**, run 20261222-112943, HTTP 200 |
| ars | postAROldBalances | POST | yes | 2026-12-01, 20261201-190858, HTTP 201 | 10 / 1 |  | **proven**, run 20261222-112950, HTTP 201 |
| ars | getInvoicesPayments | GET | yes | 2026-12-01, 20261201-190858, HTTP 200 | 13 / 0 |  | **proven**, run 20261222-112950, HTTP 200 |
| bof | getBusinessDate | GET | yes | 2026-12-11, 20261211-161513, HTTP 200 | 368 / 0 |  | **proven**, run 20261222-104822, HTTP 200 (18 calls) |
| crmcfg | getPreferences | GET | yes | 2026-11-14, 20261114-124531, HTTP 200 | 86 / 0 | 2026-11-23 | **proven**, `catalogue snapshot` |
| crmcfg | getTemplatePreferences | GET | yes | never | 0 / 0 |  | **proven**, `catalogue snapshot` |
| crmcfg | getProfileRestrictionReasons | GET | no | 2026-11-14, 20261114-124531, HTTP 200 | 86 / 0 | 2026-11-23 | **proven**, `catalogue snapshot` |
| crmcfg | getKeywordTypes | GET | yes | 2026-11-14, 20261114-124531, HTTP 200 | 67 / 0 |  | **proven**, `catalogue snapshot` |
| crmcfg | getProfileRelationships | GET | yes | 2026-11-14, 20261114-124531, HTTP 200 | 24 / 0 |  | **proven**, run 20261222-104822, HTTP 204 (3 calls) |
| rsvcfg | getAlertCodes | GET | no | 2026-11-14, 20261114-124531, HTTP 200 | 86 / 0 |  | **proven**, `catalogue snapshot` |
| rsvcfg | getDepositPolicy | GET | yes | 2026-11-14, 20261114-124531, HTTP 200 | 86 / 0 |  | **proven**, `catalogue snapshot` |
| rsvcfg | getCancellationPolicy | GET | yes | 2026-11-14, 20261114-124531, HTTP 200 | 86 / 0 |  | **proven**, `catalogue snapshot` |
| rtp | getPackages | GET | yes | 2026-11-14, 20261114-124531, HTTP 200 | 86 / 0 |  | **proven**, `catalogue snapshot` |
| rtp | getHotelPackageForecastGroups | GET | yes | 2026-11-03, 20261103-192728, HTTP 200 | 6 / 0 |  | **proven**, run 20261222-104907, HTTP 200 (4 calls) |
| fofcfg | getRevenueBucketTypes | GET | no | 2026-11-14, 20261114-124531, HTTP 200 | 86 / 0 | 2026-11-30 | **proven**, `catalogue snapshot` |
| fofcfg | getRevenueBucketCodes | GET | yes | 2026-11-14, 20261114-124531, HTTP 200 | 84 / 0 |  | **proven**, `catalogue snapshot` |
| fofcfg | getCashiers | GET | yes | never | 0 / 0 |  | **proven**, `settings check` |
| blkcfg | getBlockRateOverrideReasons | GET | no | 2026-11-14, 20261114-124531, HTTP 200 | 86 / 0 |  | **proven**, `catalogue snapshot` |
| blkcfg | getNextBlockStatusCodes | GET | yes | 2026-11-14, 20261114-124531, HTTP 200 | 86 / 0 | 2026-11-19 | **proven**, `catalogue snapshot` |
| blkcfg | getBlockCancellationReasons | GET | yes | never | 0 / 0 |  | **proven**, `catalogue snapshot` |
| lov | getTransactionCodesLOV | GET | yes | 2026-12-01, 20261201-111313, HTTP 200 | 94 / 0 |  | **proven**, run 20261222-112943, HTTP 200 (2 calls) |
| lov | getResortRateClassesLOV | GET | no | 2026-11-14, 20261114-124531, HTTP 200 | 86 / 0 |  | **proven**, `catalogue snapshot` |
| lov | getRateCategoriesLOV | GET | no | 2026-11-14, 20261114-124531, HTTP 200 | 86 / 0 |  | **proven**, `catalogue snapshot` |
| lov | getRatePlansLOV | GET | yes | 2026-11-14, 20261114-124531, HTTP 200 | 86 / 0 |  | **proven**, `catalogue snapshot`; leaves out rates that are not on sale (R-20) |
| lov | getReservationStatusesHotelLOV | GET | no | 2026-11-14, 20261114-124531, HTTP 200 | 86 / 0 |  | **proven**, `catalogue snapshot` |
| lov | getPaymentTypesLOV | GET | yes | 2026-11-14, 20261114-124531, HTTP 200 | 86 / 0 |  | **proven**, `catalogue snapshot` |
| lov | getPaymentMethodsLOV | GET | yes | 2026-12-01, 20261201-190937, HTTP 200 | 106 / 0 |  | **proven**, run 20261222-111248, HTTP 200 (6 calls) |
| lov | getRoomsLOV | GET | yes | 2026-11-14, 20261114-124531, HTTP 200 | 86 / 0 |  | **proven**, `catalogue snapshot` |
| lov | getRoomTypesLOV | GET | yes | 2026-11-14, 20261114-124531, HTTP 200 | 86 / 0 |  | **proven**, `catalogue snapshot` |
| lov | getInvItemsClassesLOV | GET | no | 2026-11-14, 20261114-124531, HTTP 200 | 86 / 0 |  | **proven**, `catalogue snapshot` |
| lov | getItemCodesLOV | GET | no | 2026-10-25, 20261025-210030, HTTP 200 | 19 / 0 | 2026-11-05 | **proven**, `catalogue snapshot` |
| lov | getTransportTypesHotelLOV | GET | no | 2026-11-14, 20261114-124531, HTTP 200 | 86 / 0 |  | **proven**, `catalogue snapshot` |
| lov | getCommissionCodeLOV | GET | yes | 2026-11-14, 20261114-124531, HTTP 200 | 86 / 0 |  | **proven**, `catalogue snapshot` |
| lov | getBankAccountsLOV | GET | yes | 2026-11-14, 20261114-124531, HTTP 200 | 20 / 0 |  | **proven**, `catalogue snapshot` |
| lov | getSourceGroupsLOV | GET | no | 2026-11-14, 20261114-124531, HTTP 200 | 86 / 0 |  | **proven**, `catalogue snapshot` |
| lov | getListOfValues | GET | yes | 2026-12-01, 20261201-190937, HTTP 200 | 7054 / 0 |  | **proven**, run 20261222-111240, HTTP 200 (8 calls) |
| lov | getNoteTypesLOV | GET | yes | 2026-11-14, 20261114-124531, HTTP 200 | 86 / 0 |  | **proven**, `catalogue snapshot` |
| entcfg | getOperaSettings | GET | yes | never | 0 / 0 |  | **proven**, `settings check` |
| evm | getEvent | GET | yes | never | 0 / 0 |  | not called: UAT test needs an event ID |
| evm | getEventsOneHotel | GET | yes | never | 0 / 0 |  | not called: no caller |
| evm | getEventsResources | GET | yes | never | 0 / 0 |  | not called: UAT test needs an event ID |
| evmcfg | getFunctionSpaceEventTypes | GET | yes | never | 0 / 0 |  | **proven**, `osem check` |
| evmcfg | getFunctionSpaces | GET | yes | never | 0 / 0 |  | **proven**, `osem check` |
| evmcfg | getFunctionSpaceConfig | GET | no | never | 0 / 0 |  | not called: no caller |
| evmcfg | getFunctionSpaceSetupStyles | GET | no | never | 0 / 0 |  | **proven**, `osem check` |
| evmcfg | getCateringRentalCodes | GET | no | never | 0 / 0 |  | **proven**, `osem check` |
| evmcfg | getRevenueTypes | GET | yes | never | 0 / 0 |  | **proven**, `osem check` |
| evmcfg | getRevenueGroups | GET | no | never | 0 / 0 |  | **proven**, `osem check` |
| evmcfg | getItemClasses | GET | yes | never | 0 / 0 |  | **proven**, `osem check` |
| evmcfg | getInventoryItems | GET | yes | never | 0 / 0 |  | **proven**, `osem check` |
| evmcfg | getCateringMenuClasses | GET | no | never | 0 / 0 |  | **proven**, `osem check` |
| evmcfg | getCateringMenuItemClasses | GET | no | never | 0 / 0 |  | **proven**, `osem check` |
| evmcfg | getCateringMenuItems | GET | yes | never | 0 / 0 |  | **proven**, `osem check` |
| evmcfg | getCateringMenus | GET | yes | never | 0 / 0 |  | **proven**, `osem check` |
| evmcfg | getCateringPackages | GET | yes | never | 0 / 0 |  | **proven**, `osem check` |

## 4. Build plan audit

**259 rows: 238 done, 3 partly done, 14 open, 4 without a mark.**

| Rows | State found |
|---|---|
| 35a, 35b, 37k, 37l | No status mark. The code and tests are there; mark them |
| 41a | Marked open, but check-in and cancel from a CSV are built (`reservation-checkin`, `reservation-cancel`) and have UAT runs |
| 43b | Open: needs a working request for a percentage discount |
| 47 | Open: UAT samples exist |
| 59k | Open, and it matters: a fixed charge or a routing removed in V5 stays on the reservation in OPERA Cloud. Batch D shows it |
| 23c, 23d | Partly done |
| 60a | Partly done (uncommitted): its document lists 130 operations, `TestRealDoc` still expects 113 |
| 60b–60k | Open (Sales and Catering events) |

**Named tests not found under that name** (876 of 1,484 tests are named in the plan; probably renamed):
19a `TestUpdateChangedSaved`, 19e `TestPostBlockLengthChanged`, 20b `TestConnection`, 20h `TestNewLayoutPersists` and
`TestNewLayoutDefaultFromOldState`, 22a `TestSameProfileEmptyV5`, 23e `TestMapLoadLists`, 24a `TestFieldDiffers`,
`TestProfileNoteNotStoredFails` and `TestProfileNoteEarlierNoteLostStops`, 24d `TestReservationAlertPostLostStops`,
24e `TestProfileAddressPostLostStops`, 32a `TestMoveFileGroups`, 44a `TestARTypeReadBack`.

**Run folders named as proof, but not on this PC:** 20261124-172711 (37e), 20261125-213802 (38a), 20261125-171020 (38b),
20261126-152322 (39d), 20261127-115833 (41b), 20261201-134933 (55d), 20261130-224638 (58a). Their proof cannot be
checked again.

**Done without live proof:** 16b out of **service** (only out of order was posted), and the read-back of a stay
record in phase 12. **Proven once only, in October or early November:** room status, out of order, deposit, guest
ledger payment, stay record, package create and update, restrictions, reservation link. Section 3 has the dates.

## 5. Earlier findings: state today

Three earlier reviews are referenced here, not repeated. "Open" means that no later phase was found and the code
still behaves as described.

### 5.1 Risk review of 2026-11-21 (`docs/migration-risk-review-findings.md`)

No build plan row or decision names an F number, so nobody can see from the plan which ones were accepted.

| ID | Subject | State today |
|---|---|---|
| F-01 | V5 check-outs after the export | **Fixed (phase 62g).** The check "In house matches V5" blocks on a guest in house only in OPERA Cloud, unless accepted with a reason |
| F-02 | In-house changes after the export | **Fixed (phase 62g), amounts excepted.** The differences 37j finds (dates, room, room types, rate code, block, share) block the gate; nightly amounts are not compared |
| F-03 | In-house guest left Reserved | **Fixed (phase 62g).** A V5 in-house guest not posted, not checked in or not in house blocks the gate, read after the last post |
| F-04 | Due-out carries the last night's amount | **Open.** `dayUseRate` still sends it |
| F-05 | V5 business date not compared | **Open for the post.** Availability balance shows both dates; nothing stops a post |
| F-06 | Gate has no money check | **Fixed (phases 62b, 62c).** A sixth check, "Ledgers match V5": each ledger is compared with its V5 report after its last posting, or marked not used; a difference blocks "complete" unless it is accepted with a reason. `utility compare` also lists money that is only in OPERA Cloud |
| F-07 | Guest ledger as one charge code | **Open.** The code's tax set-up is not checked. Oracle asks for a code without generates (section 6.3) |
| F-08 | Deposits of guests who already arrived | **Open.** Still ignored with a warning (`deposit.go:169`), whatever the amount |
| F-09 | Reservation loses its card | **Partly.** `postCardNumbers` and `cardBrands` (39a) help; a missing card is still a warning |
| F-10 | Split and Full shares | **Closed** by 18d |
| F-11 | Overbooked nights refused | **Open** for ordinary reservations; the override is for share legs only |
| F-12 | Mails and interfaces during the load | **Open.** No reminder in the app |
| F-13 | Only RESERVED, INHOUSE and CANCELED | **Open.** Oracle's import also takes only Reserved (section 6.2) |
| F-14 | Money warnings hidden | **Open.** Only child ages have a mark |
| F-15 | Packages come from the cloud rate | **Open.** V5 `RateServices` are not compared |
| F-16 | Share leg left at 0 | **Open.** Warning only |
| F-17 | Length-of-stay restrictions | **Open.** Needs the unit from V5 |
| F-18 | Negotiated rate or commission left out | **Open.** Warning only |
| F-19 | Penalty when a cancelled booking is loaded | **Open, not proven** |
| F-20 | Item shortage holds the reservation | **Open** (by decision 2026-10-26) |
| F-21 | Duplicates and V5 merges | **Partly.** The V5 ID stamp (22b, 48) and the job store check (61b, R-01) keep V5 profiles apart |
| F-22 | Privacy flags cannot be read back | **Open** |
| F-23 | Block grid source and cutoff | **Open.** Needs a V5 sample after a cutoff |
| F-24 | Operations (time zone, one tool per hotel) | **Partly.** One store per hotel (32m); `settings check` does not mention a missing time zone |

### 5.2 Consistency audit (`docs/consistency-audit-findings.md`)

| ID | State today |
|---|---|
| B1, B2 | Closed by 22a |
| B3 | Reopened as R-01 (the lock ends before the stamp is written); fix built in 61b |
| B4 | Partly: `updateChangedRecords` updates a match (59h) |
| B5, B6 | No closing row found |
| C1 | No closing row found: the duplicate search sends no status (`rsv.go:93`) |
| C2 | Partly: 21d blocks the gate, 37j lists |
| C3 | Open, as F-13 |
| C5, C7 | Shown by Reservation tracking and open steps (21c, 21d) |
| C6 | Closed by 18j |
| D1, D2, D3 | Open: the code is the only key, sub-blocks are refused, some fields are not sent |
| E1 | Partly: Create AR accounts from a CSV (22d) covers accounts left out |
| E2 | Closed by 53 and 53b |
| E3 | Partly: AR type and note (44a, 44b) |
| E4 | No closing row found |
| F1 | Open: phase 43b |
| F2 | Partly: several V5 rate codes in one stay are sent (37l) |
| F3 | Open: commission on a reservation is always off (`reservation.go:814`) |
| F4, F5 | Unknown elements are reported by Check; no decision per field found |

### 5.3 Update review and phase 32 review

- `docs/update-consistency-review.md`: U1–U7, L1 and L3 are closed by 59a–59g; L2 by 59h. Left open: 59k.
- `docs/phase-32-review.md`: H1–H7 are closed by 32k–32n. Its line "each profile identity has its own lock" is true
  for the create, not for the stamp (R-01, fix built in 61b).

## 6. Migration process against Oracle

### 6.1 Oracle has two tools, and V5OC sits next to both

| | Consulting Accelerator | OPERA Cloud Data Import (26.4) | V5OC |
|---|---|---|---|
| Loads | **Configuration**: codes, rooms, rates, packages, rules | **Transactions** from CSV | Transactions from V5 OXI XML and CSV ledgers; also rates, packages, closings |
| Source | Pre-Install Workbook (PIW, 170 sheets), filled by the hotel | Hotel fills Oracle's CSV templates | V5's own exports |
| Run by | Oracle or partner consultant, with the hotel's sign-off | Hotel user with the import task | Migration team |
| Order | UAT first, sign-off, then production | One cycle per property, 14 days | Six steps, any number of runs |
| Second load | Import flag per line | None: no delta mode | Updates, cancels, reinstates |
| Proof | Checklist, Pre-Go-Live Validation | Error file per upload | Read-back per record, tracking, Verify gate |

**The Accelerator does not replace V5OC, and V5OC does not replace the Accelerator.** V5OC needs the codes the
Accelerator creates: its mapping files can only point at codes the PIW import has put in OPERA Cloud.

### 6.2 Entity by entity against Oracle's Data Import

| Data | Oracle Data Import | V5OC | Result |
|---|---|---|---|
| Profiles | Guest, contact, accounts; **no match, no merge** | Strict match, V5 ID stamp, update | V5OC stronger, except R-01 |
| Preferences, keywords, negotiated rates, commission | Not named on the page | Sent and re-synced | V5OC stronger |
| Future reservations | Status Reserved only; **a new confirmation number**, the V5 number is kept as an external reference | Same: Reserved, V5 number kept as PMSID | Equal |
| In-house | Reservation set to Arrival; check-in by hand | Checked in by the tool | V5OC stronger |
| Cancelled | Not loaded | Loaded and cancelled, or cancelled later | V5OC wider |
| Block pickup | **Not linked:** rooms are taken from the house | Linked to the block | V5OC stronger |
| Shares, routing, fixed charges, packages | Not named on the page | Sent | V5OC wider |
| Cards | Not loaded | Token, or number by decision 2026-10-31 | V5OC wider; more risk |
| Blocks | Primary blocks only; no sell limits, sub-blocks, packages or several rate codes; then run **Synchronize Block Occupancies** | Primary blocks; no sub-blocks | Equal; see D-06 |
| Deposit, guest and AR ledger | After the reservations, with OPERA Cloud confirmation numbers | Same order, found by V5 number | Equal; see D-04 |
| Stay history | Four statuses, with revenue | One stay per file, with revenue | Equal |
| Out of order, out of service | Begin date from the business date on; then run **Room Inventory Synchronization** | Same date rule | Equal; see D-06 |
| Room status | Yes | Yes | Equal, except R-03 |
| Events, activities, budgets, Track It | Yes | Events planned (60b–60k); others no | Oracle wider |

### 6.3 Where V5OC's process differs from Oracle's

- **D-01 Sign-off.** Oracle asks the hotel to sign the checklist for UAT and again for production. V5OC has one
  mark, "Mark migration complete", without a name. *Proposal:* record who signed and when, per area.
- **D-02 Configuration first.** The Accelerator's order is property, rooms, transaction codes, packages, rates. V5OC
  does not check that the PIW import is finished; missing codes show up one by one in Check. *Proposal:* a short
  "OPERA Cloud is ready" check before Step 2: the counts of the mandatory lists (room types, rooms, transaction
  codes, packages, rate codes).
- **D-03 Rates and packages can be loaded twice.** The PIW has sheets for Rate Codes, Pricing Schedules and Package
  Codes, and IHG's deck says V5 rates and packages "can be extracted into Accelerator". V5OC also loads them. When
  both do, V5OC finds the code and matches or updates it. *Proposal:* one owner per hotel, written down (Q5).
- **D-04 Transaction codes for balances.** Oracle: deposits need a payment type, guest and AR balances a
  sales or non-revenue charge code **without tax generates** and not for manual posting. V5OC checks that the code
  exists, not its set-up (F-07). *Proposal:* show Oracle's rule on the Connection screen, and check it if a read
  returns it.
- **D-05 Balances and room status.** In the Accelerator journey these transfers and the Pre-Go-Live Validation are done
  by Oracle. V5OC does them as utilities. The ledger comparison is part of the Verify gate since phase 62c
  (F-06); the room status is not.
- **D-06 Synchronisation after the load.** Oracle tells the user to run Synchronize Block Occupancies after blocks
  and Room Inventory Synchronization after out of order rooms. V5OC never mentions them. Whether a load through
  OHIP needs them is **not known** (Q6).
- **D-07 OPERA Controls.** The decks say controls are not imported by the Accelerator and are set by hand. V5OC
  depends on some (child buckets, duplicate communication, share rules). *Proposal:* list them in one place.

### 6.4 PIW sheets that supply the cloud codes of V5OC's mapping files

| V5OC mapping | PIW sheet |
|---|---|
| RoomTypes, Rooms | Room Types, Rooms |
| RatePlan, RateCategories, RateClasses | Rate Codes, Rate Categories, Rate Classes |
| PackageProduct | Package Codes |
| TransactionCodes | Transaction Codes |
| MarketCodes, SourceCodes, SourceGroup | Market Codes, Source Code, Source Groups |
| PaymentTypes | Payment Types |
| GuaranteeCodes, ReservationTypeToBlockStatus | Reservation Types |
| BlockStatus | STATUS_CODES, Status Flow |
| BlockRateOverrideReasons | RATE_OVERRIDE_REASONS |
| DepositPolicyCodes, CancellationPolicyCodes | Deposit Rules, Cancel Penalty Rules |
| ComissionCodes; setting `commissionBankAccount` | COMMISSION_CODES; BANK_ACCOUNTS |
| Alerts | ALERT_MESSAGES, M_Global Alert Definitions |
| AddressTypes, Phone, EmailTypes | ADDRESS_TYPES, COMMUNICATION_TYPES |
| IdentificationTypes, Language, VipStatuses | ID_TYPES, Languages, VIP_LEVELS |
| HotelPreferences, HotelPreferencesGroup, HotelPreferencesToGroup | PREFERENCES, Preference Groups |
| CommentTypes, CommentTypeProfile | NOTE_TYPES |
| DepartmentCodes, TransportTypes | Departments, TRANSPORTATION |
| InventoryItemCodes, InventoryItemTypes | ITEM_INVENTORY, ITEM_CLASSES |
| OutOfOrderReasons, RoutingCodes | OOO & OOS Reasons, ROUTING_CODES |
| Setting `cashierId` | Cashiers |

**No sheet found, so somebody must set these up by hand:** KeywordTypes (V5OC's ID stamp needs one),
MembershipTypes and MembershipLevels (only MEMBERSHIP_CLASSES exists), BlockOwnerCodes, ProfileRestrictionReasons,
PackageGroups, RevenueBucketCodes, relationship types and AR account types. RestrictionCodes, AllocationToBlockStatus,
CommentLocationTypes and BookingMedium are fixed OPERA or OHIP values, not configuration.

### 6.5 Oracle statements that contradict each other

- Import file size: 10 MB in one place, 15 MB in another.
- Availability: "checked" in one place, "imported irrespective" of availability in another.
- Asynchronous OHIP calls: 100 and 250 POSTs a minute.

They do not affect V5OC today. No public Oracle page about the Consulting Accelerator itself was found; that part
rests on the files in `docs/Accelerator`.

## 7. Records left in HRSSG-UAT by this review

Posted on 2026-12-22 with the hotel's own job store (`hotels/HRSSG-UAT/store`). All records are invented. No cloud ID is
shared by two V5 records. "Demo" and "Review" are in every guest and company name.

| Batch | V5 ID | Record | Cloud ID | Read back |
|---|---|---|---|---|
| A | 9481201 | Guest "Review_Guest, Demo" | 8412802 | VIP, birth date, nationality, address, 3 preferences, keywords, relationship |
| A | 9481202 | Guest "Review_Sharer, Demo" | 8412804 | by the tool |
| A | 9481203 | Travel agent "Demo Review Travel" | 8411776 | Keywords, phone, commission 10P, routing RM and ALL, negotiated rate B-BAR for 2027 |
| A | RVW1222 | AR account of the travel agent | 141162 | Number, name, address |
| B | RVWBF | Package | RVWBF | Price 15 for 2027, transaction code 2000, in the rate's first schedule. OPERA Cloud added a schedule 2028–2037 at 0 (R-19) |
| B | RVWTEST | Rate, 2 schedules (180 and 200) | RVWTEST | Dates, amounts, room types, package |
| B | RVA100527X | Block, 10–14 May 2027, DEF | 173629 | Status, dates, rate code, 3 rooms a night. Night rate 150 accepted, but not shown by the read used |
| B | RVB100927X | Block, 10–12 Sep 2027, TEN | 173630 | Status, dates, rate code, 1 room a night. Night rate 140 accepted, but not shown by the read used |
| C | 8481201 | Block reservation, pays the share | 1092936 | 150 a night, share, routing to the agent, fixed charge 25.00 |
| C | 8481202 | Second guest of the share | 1092940 | NORATE 0, share with 1092936 |
| C | 8481203 | Block reservation | 1092938 | Room routing to 1092936 |
| C | 8481204 | Room 0111, 20–22 Sep 2027 | 1092939 | Room, 150 a night |
| C | 8481205 | In-house guest, room 0109, 21–23 Nov 2025 | 1092937 | Still Reserved: **check-in refused**, room dirty, then clean |
| C | 8481290 | Stay of 6 Oct 2025 | 776520 | Room 0105, RACK, revenue 150 |

**Changed by batch D1 (second export), read back:**

| V5 ID | Now in OPERA Cloud |
|---|---|
| 9481201 | New street; VIP status, keyword RVW2 and preferences ADJ and AWAYL gone |
| 9481203 | B-BAR from 1 Feb 2027, routing ALL gone. **Commission still 10P, not 15P** (R-22) |
| RVWBF, RVWTEST | Price 18; schedules 185, 200 and 210 |
| RVA100527X | Ends 15 May 2027, rate 155 on the first four nights. **The new night has 0 rooms** (R-21) |
| RVB100927X | Moved to 12–14 Sep 2027, 1 room a night |
| 8481201, 8481202 | Share broken, both still in the block; 8481202 now RACK 120. **Fixed charge of 8481201 still there** (R-04) |
| 8481203 | Cancelled |
| 8481204 | DXTB at 170, no room; deposit 1.00 (batch E) |

**Added by batches B2 and E:** rate BNB closed on 10 Aug 2027; block RVA100527X closed for arrival on 13 May 2027; room 0111
out of order 1–2 Nov 2027 and out of service 5–6 Nov 2027. Room 0109 was set to clean and back to dirty.

**After D2, the ledgers and batch F, read back:**

| V5 ID | Now in OPERA Cloud |
|---|---|
| 9481203 | No commission. AR account RVW1222 (141162) deleted; **RVW1223 = 141163**, balance 1.00, credit limit 1500, type DFT (R-24), one note. Second negotiated rate BNB for 2026 |
| 9481201 | One note |
| 9481202 | Address, phone, preference NS, relationship with the travel agent |
| RVA100527X | 3 rooms at 155 on 14 May 2027 (hand-made request, R-21), one note |
| RVB100927X | Cancelled |
| 8481201, 8481202 | Shared again; each keeps its own rate (150 and 120) |
| 8481203 | Reinstated by D2, cancelled again by batch F (number 27022403) |
| 8481204 | Comment, alert, SYNXIS reference, TA record locator, UDFC23, fixed charge 10.00, linked to 8481201; deposit 1.00 |
| 8481205 | **In house** in room 0109; folio window 1 = 2.00, window 2 = −1.00 |
| 8481294 | Reservation 1092956 on RVWTEST, 20–22 Sep 2027, 200 a night (hand-made request for Q9). **Not in the job store** |
| 8481295 | Reservation 1092493 on TESTSPA, 20–22 Sep 2027, 200 a night (hand-made request for Q9). **Not in the job store** |
| 8481296 | Reservation 1092505 on TESTSPA, 20–22 Sep 2027, 160 a night, posted by the tool with the R-20 fix; OPERA Cloud attached the rate's spa package |
| RVA100527X | After the R-21 fix: ends 16 May 2027, 3 rooms a night at 155, one reservation on 14 May |
| 8481297 | Reservation 1093209 in block RVA100527X, 14–15 May 2027, 155 a night, posted for the R-21 fix |
| 9481211, 9481212 | Guests "Review Demotwin" 8413664 and 8413666 with the same details, posted for the R-01 fix; permanent, do not merge them |

**Room 0109 is still Inspected and occupied.** It was dirty before the test. The tool refuses to set it back (R-03).

| Batch | First run | Second run |
|---|---|---|
| A | `20261222-104822`, 11 requests and the AR account, all accepted | `20261222-104849`: 3 skipped, no write |
| B | `20261222-104907`, 9 writes, all accepted | `20261222-105024`: 4 skipped, no write |
| C | `20261222-104941`, 10 writes accepted, check-in refused | `20261222-105344`: 6 skipped, only the check-in tried again |
| B2 | `20261222-111058`, 2 closings accepted | `20261222-111555`: 2 skipped, no write |
| D1 | `20261222-111117`, 26 writes accepted, 2 refused (R-21, R-22) | `20261222-111431`: the commission tried again and refused, 1 block update sent (R-21), nothing else |
| E | `20261222-111216` to `-111254`, 5 writes accepted | `20261222-111603`, `-111609`: already there, no write |
| D2 | `20261222-112819`, 6 writes accepted | `20261222-113216` (block and agent only): no write |
| Check-in | `20261222-112914`, accepted | not repeated |
| Ledgers | `20261222-112943`, `-112950`, 3 writes accepted | `20261222-113221`, `-113227`: posted by an earlier run, no write |
| F | `20261222-112959` to `-113043`, 18 writes accepted | 18 lines Done, no write |

- **Exit code 1 on every run** comes from an earlier test, not from these records: reservation 8480592 waits for a
  block that is full (SBK170527X). Each run tries it again, and 16 more block links wait. In batch C the check-in adds to it.
- **D2 was not repeated for 8481203:** its file would have reinstated the reservation that batch F had just cancelled.
- **To clear later in OPERA Cloud:** check out 8481205 (folio balance 1.00) and set room 0109 as you want it; cancel 8481294, 8481295, 8481296, 8481297, 8481201,
  8481202
  and 8481204 (return the deposit of 1.00 first); cancel block RVA100527X; close rate RVWTEST and package RVWBF; remove the two
  closings and the two room ranges; clear the balance of AR account RVW1223. The profiles and the stay record stay.

## 8. Decisions needed

**To fix first (proposed phases, nothing is built):**

1. ~~R-01, two V5 profiles on one cloud profile.~~ Built and proven on UAT (phase 61b).
2. ~~R-21, the rooms of a longer definite block, and the step that cannot start again.~~ Built and proven on UAT (phase 61c).
3. ~~R-20, the rate list with every rate, also those not on sale.~~ Built for reservations (phase 61a).
4. ~~F-06, the ledger comparison in the Verify gate.~~ Built and checked in the app on UAT (phases 62b, 62c). ~~R-02~~, an amount
   that changed, is built and proven on UAT (phase 62a).
5. ~~R-13, the business date in the dry run.~~ Built and checked on UAT (phase 62d).
6. ~~R-22 and R-24~~ (built and proven on UAT, phase 62e), ~~R-04, R-10 and R-11~~ (built and proven on UAT, phase 62f). ~~R-23~~ is built and proven on
   UAT (phase 61d).
7. F-01 to F-03: the in-house comparison in the Verify gate.

**Questions only you can answer:**

- **Q1 (R-03)** Answered and built (2026-12-24, phase 62h): no; the tool warns with both statuses and sends nothing.
- **Q2 (R-05)** When V5 takes a room off a reservation, should OPERA Cloud lose the room too? *Suggestion:* yes, after one UAT test.
- **Q3 (R-10)** How does V5 export a room type removed from a block: 0 rooms, or no row? A sample settles it.
- **Q4 (R-15)** HRSSG: which `migrationPaymentMethod` replaces DBF? Should GPRO/GTEN/GDEF go back into the mapping?
- **Q5 (D-03)** Who owns rates and packages: the Accelerator or V5OC?
- **Q6 (D-06)** Do blocks and out of order ranges loaded through OHIP need Oracle's two synchronisation jobs? *Suggestion:* ask Oracle.
- **Q7 (F-04)** Should a due-out carry amount 0? V5 has already charged that night. *Suggestion:* yes.
- **Q8 (F-13)** What should happen to waitlist, prospect and no-show reservations? *Suggestion:* a list for the hotel, no posting.
- **Q9 (R-20)** Answered and built (phase 61a): reservations are posted with a warning. Do blocks, stays or closings on such a rate
  occur in your hotels? *Suggestion:* only then test them on UAT and extend the fix.
- **Q10 (R-21)** Answered and built (phase 61c): `ACTUAL` alone where OPERA Cloud refuses `INITIAL`.
- **Q11** Answered by the live test: HRSSG accepts a check-in only in an Inspected room, not in a Clean one. Should Validate warn
  before the post when the room of an in-house guest is not ready? *Suggestion:* yes.
- **Q12 (R-24)** Answered and built (phase 62e): the tool checks the type against the hotel's list; CITY does not exist at HRSSG.

## 9. What was read, and what was not

**Read in full:** the write path of every operation.

- `ohip`: client, retry, locked, record, readonly, breaker, arledger, ledger, hsk, stay; `auth/token`.
- `orchestrator`: post, reservation, update, reservation_update, the share files, the block files, blocklink, rate, package,
  restriction, fixedcharge, roomrouting, cancel, checkin, reinstate, older, dedupe, keywords, stamp_match, pool, control, stay,
  commission, negotiated, preferences, the profile files, relationship, recover, needed.
- `transform`: profile, reservation (with segments, discount, update), share, block (with update, status, link, cancel), rate,
  package, restriction, stay, checkin, cancel.
- `store`: durable, label, protect, recover, hotel and the first half of `store.go`. `utility`: all but `compare_rooms`.
- `update`: update, field, the action files, AR, linked, profile and reservation parts. `ui/verify.go`, the production hook.

**Read only in part or searched:** `orchestrator/plan.go` after line 420, `update/reservation_share.go`, `update/remove_stamp.go`,
`oxi`, `mapping`, `preflight`, `monitor`, `config`, `cli`, `ui`, the frontend.

**Not read:** `orchestrator` dryrun, files, trail, items, messages, latest, filekinds; `store` records, resolve, calls;
`transform` package_update, reservation_routing, fixedcharge, araccount, ar_update and the `*_add` files; `update` block_note,
profile_note, reservation_comment; the smaller `ohip` wrappers (their calls are in section 3). Rarer defects may still be there.

**Not tested:** production, load with real volumes, another chain or hotel, and the desktop screens.

## 10. Sources

**In this repository:** `docs/build-plan.md`, `docs/decisions.md`, `docs/ohip-operations.md`, `docs/cli-contract.md`, the three
earlier reviews named in section 5, and `docs/Accelerator/` (APAC guide, Accelerator deck, Accor MEAPAC workflow v1.2, IHG
introduction 13 April 2026, PIW version 2.5).

**Oracle:**

- [Importing Data, OPERA Cloud 26.4](https://docs.oracle.com/en/industries/hospitality/opera-cloud/26.4/ocsuh/c_system_setup_importing_data.htm)
- [Importing Data, OPERA Cloud 22.2](https://docs.oracle.com/en/industries/hospitality/opera-cloud/22.2/ocsuh/c_toolbox_system_setup_importing_data.htm)
- [OHIP limits](https://docs.oracle.com/en/industries/hospitality/integration-platform/ohipu/c_limits.htm)
- [Hospitality service descriptions](https://www.oracle.com/contracts/docs/hgbu-cloud-service-desc-2665321.pdf)
- [HRS data migration tool on Oracle Marketplace](https://marketplace.oracle.com/media/152044446/other/HRS_Data_migration_tool.pdf)
