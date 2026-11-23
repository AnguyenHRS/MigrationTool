# Phase 32 review: post consistency, store safety, worker throughput

Second review of phase 32 (user, 2026-11-22). It answers four questions:
- Can the live post lose or duplicate migration data?
- Can it change OPERA Cloud data without saying so?
- Can it re-create the job store?
- How fast does it post with 1, 8 and 12 workers, and what is the risk of more?

Three read-only code reviews traced the post, the store and the worker pool; the key findings were checked again in the code. The fixes are build-plan rows 32i-32n. This file is part of 32h and is reviewed by the user.

## 1. Verified safe

| Area | What holds | Where |
|---|---|---|
| Sent but still pending | Before every send, the job is set to inflight and the call-log row is written with code -1. If that row cannot be written, the send is refused | `ohip/record.go:71`, `store.go:510` |
| Result after a send | `DoneSeed` writes done and the version in one transaction. Results are written without the run's cancel, with 3 retries. Failing that, they go to `results.jsonl` (synced) and the run stops. Replay applies only while the job is still inflight | `durable.go:183`, `store/recover.go:160` |
| POST after a timeout or 5xx | Never re-sent by the retry layer. A 429 is retried (the gateway refused it before OPERA saw it) with jitter and `Retry-After` | `ohip/retry.go:92` |
| Check before create | Every create type reads OPERA Cloud first: profile (V5 stamp, then identity), AR account, reservation (PMSID), block, block grid and status, rate, package, restriction, stay, keywords, commission, folio routing, shares, check-in, cancel | `post.go:994`, `reservation.go:587`, `block.go:327`, `rate.go:453`, `package.go:363` |
| Dry run, validate | Open the store read-only and never create it | `store.go:287` |
| Store replacement | `--restore-store` and `--new-store` move the old files aside as `.aside-*`, all or nothing, and never delete them | `store/protect.go:261` |
| Schema upgrade | A `VACUUM INTO` backup is taken first. The upgrade runs in one transaction. The only `DROP`s are of a view | `store.go:346` |
| Deletes | No `DELETE FROM jobs` exists. Every other `DELETE` or `UPDATE` is scoped | store package |
| Ordering | It holds at any worker count: profiles finish before reservations start, share legs wait for their main leg, and each guest and each profile identity has its own lock | `post.go:560`, `reservation.go:100`, `post.go:926` |

## 2. High findings (fixed in 32i-32n)

| # | Finding | Failure scenario | Row |
|---|---|---|---|
| H1 | A timeout can create a record twice in one run | A create times out (60 s per try) or gets a 5xx. The verify searches run 5 s and 20 s later (`DefaultVerifyDelays`, `post.go:159`). If they find nothing yet, the loop creates again (`post.go:1048`). When OPERA stored the first create late, there are two records. The second ID is marked done, so the orphan is never seen again. The same pattern is in `reservation.go:623`, `block.go:376`, `rate.go:492` and `package.go:391`. Profiles are the weakest case: the V5 ID keyword is added only after the create | 32k |
| H2 | Retried PUTs can add things twice | Retry repeats every PUT after a timeout or 5xx (`retry.go:93`). Several PUTs add rather than replace: `putRoutingInstructions`, keyword and note adds, and updates with sub-records without IDs. The folio routing read-back only checks that the entry is present, so a duplicate goes unseen | 32l |
| H3 | The missing-store check depends on `runs/` | `store.Open` refuses a missing store only when `runs/*/post.log`, or a `summary.json` with mode post, sits next to the store (`store.go:249`, `protect.go:373`). The backups and the app's `lastPost` live in the same folder. If `runs/` is moved or deleted, or `--store` names another folder, a new empty store is created silently and everything is posted again | 32m |
| H4 | A first post that stops on its input marks the hotel as "has posted" | `post.log` is written (`cli/post.go:176`) before the input check and `StartRun` (`:217`). The store stays blank but history now exists, so every later post is refused and the user is pushed toward `--new-store` | 32m |
| H5 | The blank-store refusal can be bypassed | `Blank()` counts any `runs` row, and `monitor`, `resolve apply`, `store import-legacy` and `utility post` all write through plain `store.Open`. One `monitor` run makes a blank, lost store look used | 32m |
| H6 | Utility and update posts skip the 32e protections | `openUtilityStore(live)` is a plain `store.Open` (`cli/utility.go:473`, `update.go:127`). These posts get no sync-folder check, no `quick_check`, no blank refusal, no backup and no recovery. The app's utility gate never calls `storeProblem()`. These are ledger posts, which cannot be repeated safely | 32n |
| H7 | Two copies of a hotel folder can post to one OPERA Cloud hotel at once | The lock is per store file, so a copied folder or a `runs/uat-*` store has its own lock. "One copy posts at a time" is documented only, not enforced | 32m |

## 3. Medium and low findings (for the user to decide)

"Proposed" is Claude's proposal (32h, 2026-11-23); the user changes any at review. "New row" means a build-plan row added only once the user accepts it.

| # | Finding | Where | Proposed |
|---|---|---|---|
| M1 | A profile re-created after a lost answer gets no "created beside N profiles" warning: it is issued at try 0 only. Fixed with 32k | `post.go:1032` | Done (32k) |
| M2 | An older export posted in a later run overwrites newer data. The OXI label is not kept in the store | `messages.go:36`, `update.go:58` | Runbook: post the exports in the order V5 wrote them (docs/after-a-crash.md). New row: keep the OXI label of the version sent and refuse an older one |
| M3 | A matched hotel record (no version) is overwritten by `updateChangedRecords`, with no warning for each record | `post.go:1014`, `update.go:64` | New row: one warning per matched record that an update overwrites |
| M4 | A commission account with another bank account is deleted with no problem line | `commission.go:80` | New row: a warning naming the account and its bank account |
| M5 | A crash between the create and saving its result counts as "matched", not "created", for profiles, reservations and blocks. Also (32k): a lost create found by the next run gets no version seed (profile, reservation, block, rate) | `post.go:1013`, `reservation.go:593`, `block.go:337` | Accept the count as a limit. New row: seed the version when a lost create is found, so the next export is compared with what was sent |
| M6 | The create job's file hash never moves forward after an update | `store/resolve.go:141`, `changed.go:28` | New row: find out whether change detection re-sends because of it; fix only if it does |
| M7 | Backup rotation (5 newest) can push every good backup out, and restore offers only the newest | `store/protect.go:203`, `:296` | New row: also keep the first backup of each day (7 days); the app and `--restore-store` offer a list |
| M8 | Executables from before 32e have no store protection | | Runbook item (docs/after-a-crash.md) |
| L1 | Stop is checked only once before the post-phases | `post.go:603` | Accept as a limit |
| L2 | `Begin` allows inflight → inflight. It is safe today only because each record is in a run once | `store.go:511` | Accept; a code comment when the code is next changed |
| L3 | No lock on the AR account number. The AR job is keyed by the profile, so two V5 profiles with one AR number can both create it at once | `post.go:1234` | New row (small): an AR number on two profiles of a run is an error before posting |
| L4 | `resolve apply` has a dead `ErrNotExist` guard | `cli/resolve.go:104` | Remove when `resolve` is next changed |
| L5 | Set-aside names are stamped to the second (a rename on Windows overwrites) | `store/protect.go:262` | New row (small): a unique suffix when the name exists |
| L6 | `StartNew` drops the lock briefly between the set-aside and the new store | `store/protect.go:357` | Accept: the CLI holds the hotel lock (32m) across it; the app's Start a new store runs only while the app is idle |
| L7 | A non-store SQLite file given as `--store` gets the tool's tables added | `store.go:346` | New row (small): refuse a file that has tables but no `jobs` table |
| L8 | The card masking hides the run ID in `post.log` (`post XXXXXXXXXX5753 started`, the backup name too), so the trail cannot be matched to its run folder (seen on UAT 2026-11-23, section 4) | `orchestrator/trail.go`, the store's Mask | New row: the run ID is never masked (mask only digit runs that pass the Luhn check, or write the run line unmasked) |

Also open from the Done notes: `changeProfileCashieringDetails` is treated as a replace, not marked NoRepeat (32l); interrupted utility and update runs are not summed up by the recovery (32n); the hotel lock and record are per Windows user and PC, and `resolve apply` and `monitor` take no hotel lock (32m). Proposed: accept as limits, written in decisions.md 2026-11-23.

## 4. Throughput per number of workers (32i)

### Offline benchmark
- **Method:** `go/internal/cli/perf_test.go`, build tag `perf`. The real `post` command runs in process against liveFake, on host `perf.oc-test.com` dialled to the fake, so no production switch is used and nothing reaches OPERA Cloud. In front of the fake sits a layer that adds:
  - a fixed delay per call;
  - 150 ms for each new connection (TCP + TLS);
  - a profile search that answers by name, as OPERA does.
- **Input:** 40 guest profiles cloned from sample 49463, and 20 reservations cloned from 29525401, each with its own guest and one shared travel agent. That gives 81 records created and 243 calls.
- **Run (2026-11-22):** `go test -tags perf -run TestPostThroughput -v ./internal/cli`.
- **Columns:**
  - "Idle conns" is the connection setting: `default` is Go's 2 idle connections per host (the tool today); `workers` is workers + 4 (the 32j fix).
  - "Conns" counts the new connections opened.

| Per call | Idle conns | Workers | Wall | Records/min | Calls/s | Conns | Duplicates |
|---|---|---|---|---|---|---|---|
| 300 ms | default | 1 | 76.8 s | 47 | 3.2 | 1 | 0 |
| 300 ms | default | 4 | 21.7 s | 166 | 11.2 | 8 | 0 |
| 300 ms | default | 8 | 13.6 s | 264 | 17.8 | 51 | 0 |
| 300 ms | default | 12 | 10.3 s | 351 | 23.7 | 76 | 0 |
| 300 ms | default | 16 | 9.8 s | 365 | 24.7 | 90 | 0 |
| 300 ms | workers | 8 | 13.9 s | 259 | 17.5 | 8 | 0 |
| 300 ms | workers | 12 | 10.6 s | 340 | 23.0 | 12 | 0 |
| 300 ms | workers | 16 | 9.6 s | 373 | 25.2 | 16 | 0 |
| 1 s | default | 1 | 248.4 s | 14 | 1.0 | 1 | 0 |
| 1 s | default | 4 | 66.3 s | 54 | 3.7 | 7 | 0 |
| 1 s | default | 8 | 38.3 s | 94 | 6.3 | 24 | 0 |
| 1 s | default | 12 | 28.0 s | 129 | 8.7 | 58 | 0 |
| 1 s | default | 16 | 24.4 s | 148 | 10.0 | 66 | 0 |
| 1 s | workers | 8 | 38.2 s | 94 | 6.4 | 8 | 0 |
| 1 s | workers | 12 | 27.9 s | 129 | 8.7 | 12 | 0 |
| 1 s | workers | 16 | 23.9 s | 151 | 10.2 | 16 | 0 |

Every case had no failed, unfinished or duplicate records, and no 429s.

### Reading
- **The 300 ms row is closest to real OPERA Cloud.** At 1 worker it gives about 1.3 s per profile, against about 1.4 s measured on PDXSIN-UAT (decisions.md 2026-11-21). For comparison, the original HRS tool does about 25 profiles/min.
- **Scaling:** close to linear up to 8 workers (5.6x at 8), then flattening. From 12 to 16 adds about 4% at 300 ms. The reasons:
  - each phase waits for its slowest record;
  - reservations queue on their shared agent profile;
  - the store's one connection (about 16 ms per record, 32g) and the trail's flush to disk per record are one at a time.
- **Connections:** with Go's default of 2 idle connections, 8-16 workers open 51-90 new connections instead of 8-16. Speed changed little offline. Against OPERA Cloud, every extra connection is a TLS handshake through the gateway and may count toward its limits, so 32j is worth doing as hygiene, not for speed.

### Risks above 8 workers
- **Throttling (429):**
  - Each worker backs off on its own, and nothing limits the total. A write still throttled after 4 tries fails.
  - A 429 does not count toward the outage breaker, so a throttling storm does not pause the post.
  - No 429 rate from OPERA Cloud has been measured yet.
- **The hotel is live during cut-over:** more parallel writes collide more often with front-desk work (409). A 409 is retried on PUT only.
- **Outage breaker:** its "in a row" count is shared, so other workers' successes reset it and a partial outage pauses the post later.
- **Limit overtaking:** with a limit above `workers`, up to `workers`−1 records per phase can slip to the next post (decisions.md 2026-11-21).
- **H1 and H2:** each of these becomes more likely under load (more timeouts and 5xx).
- **Little gain past 12:** the phase barriers and the serial parts cap the speed.
- **What does not grow:** memory does not depend on `workers`. Profile-before-reservation order and share order hold at any count.

### Throttle case (offline)
- **Setup:** the fake answers 429 with `Retry-After: 1` above 6 calls at once; 300 ms per call; idle connections = workers + 4.

| Workers | Wall | Records/min | Calls | 429s | Created | Failed | Unfinished | Duplicates |
|---|---|---|---|---|---|---|---|---|
| 4 | 21.7 s | 166 | 243 | 0 | 81 | 0 | 0 | 0 |
| 8 | 15.1 s | 239 | 251 | 24 | 77 | 0 | 4 | 0 |
| 12 | 15.2 s | 237 | 258 | 63 | 69 | 0 | 12 | 0 |
| 16 | 13.2 s | 272 | 273 | 98 | 63 | 0 | 18 | 0 |

- **Effect:** above the hotel's limit, more workers buy little speed and leave more records unfinished. A record still throttled after the 4 tries waits for the next post.
- **Safety:** nothing is lost or duplicated. In this fake, a 429'd create is never stored, as with a real gateway refusal.
- **Breaker:** a 429 does not count toward it, so a throttled post never pauses; it only leaves work behind.

### UAT calibration (HRSSG-UAT, 2026-11-23, after the user's "post")
- **Input:** three folders of 30 never-posted guest profiles each, `samples/perf-32i-w1`, `-w8` and `-w12`, copied from `samples/lag-32a`. Dry runs on 2026-11-22: 30 planned each, 0 errors.
- **Store and mapping:** a job store copy and a frozen mapping copy in `hotels/HRSSG-UAT/runs/uat-32i`.
- **Command:** `--limit 30`.
- **Calls per profile:** 6:
  - 2 identity search GETs;
  - the create POST;
  - the keyword read (GET), the keyword PUT and the read-back (GET).
- **Runs:** 20261123-075753 (1 worker), -080002 (8 workers) and -080028 (12 workers).
- **Measurements:** taken from the `HttpRequest` table, from the first to the last profile call.

| Workers | Created | Failed | Calls | Profile phase | Records/min | Mean call | p50 | p95 | Max | 429s | No answer |
|---|---|---|---|---|---|---|---|---|---|---|---|
| 1 | 30 | 0 | 183 | 110.0 s | 16 | 604 ms | 435 ms | 999 ms | 5,273 ms | 0 | 1 |
| 8 | 30 | 0 | 182 | 11.0 s | 163 | 448 ms | 358 ms | 846 ms | 1,990 ms | 0 | 0 |
| 12 | 30 | 0 | 182 | 7.8 s | 230 | 436 ms | 375 ms | 762 ms | 1,516 ms | 0 | 0 |

- **Scaling:** real OPERA Cloud scaled better than the model: 10x at 8 workers, 14x at 12.
  - Call times did not grow with load; the 1-worker run's mean includes one call of about 5 s (see the connection reset below).
  - No 429 was seen, but each burst was short (8-11 s, about 17-23 calls/s). A long run at 12 workers is still untested.
- **Per profile at 1 worker:** about 3.7 s, against 1.4 s on PDXSIN-UAT (decisions.md 2026-11-21). HRSSG adds the keyword step, 3 calls per profile.
- **Connection reset (H2, live):** in the 1-worker run, one keyword PUT (profile 8071686) lost its connection after 4.8 s ("An established connection was aborted by the software in your host machine"). The retry layer re-sent it, it answered 200 and the read-back passed.
  - A read-only probe (getProfile, temporary test file, removed after) showed the V5 keyword only once on 8071686 and on 8071804. Re-sending the same keyword type and value does not duplicate it in OPERA.
  - So a keyword add is effectively safe to repeat. The other adds in H2 (folio routing, notes) are not shown safe.
- **DNS failure (H4, live):** the first attempt (run 20261123-075709) failed on a DNS lookup of the token host before any call (a transient network fault on this PC; a retry a minute later worked).
  - Its run folder holds `post.log` and `problems.jsonl` but no summary, and the store has no run row for it.
  - On a hotel's first post, that folder alone would make every later post refuse with "this hotel has posted before".
- **New finding L8: masking hides the run ID.** The card masking treats the 14-digit run ID as a card number. `post.log` shows `post XXXXXXXXXX5753 started` and `backup\store-XXXXXXXXXX5753.db`, so the trail cannot be matched to its run folder or backup file. No data is exposed. Fix: mask only digit runs that are not the run ID (or that pass the Luhn check), or write the run line unmasked.

### Recommendation
- **Default 8 workers:** about 160 profiles/min on UAT, 10x one worker, with no 429.
- **Maximum 12 for a cut-over:** about 230 profiles/min, after 32j and with a watch on 429s and unfinished records in the summary.
- **More than 12:** not recommended. Offline it adds about 4%, and under throttling it only leaves more records unfinished.
- **If a hotel throttles:** lower `workers`. Rate limits differ per OHIP environment, and no long run has been measured.
- **Who decides:** the user, with 32h. Decided 2026-11-23: the setting stays default 4, range 1-16; 8 and 12 are guidance (decisions.md 2026-11-23).
