# After a crash: what to do when a post stops

For the person who posts. It covers a post that stopped because the app, the PC or the network
failed, and the store problems the tool refuses to post with. The tool never creates a record twice
because of a crash: what it sent is in the job store, and the next post reads OPERA Cloud first for
every record it left unfinished (decisions.md 2026-11-21, 2026-11-23).

## 1. The post was interrupted

**What you see.** Step 5 (Post migration) shows: "The post of <time> was interrupted: the app or
the PC stopped while it ran." with the buttons **Sort files** and **Open run folder**. The CLI writes
`warning: the post <run> was interrupted; its summary is in <folder>` at the start of the next live
post.

**What the tool already did** (when the app started, when the hotel was selected, or at the next post):
- results kept in `runs/<run>/results.jsonl` were written to the store (the file is renamed
  `results.replayed.jsonl`);
- write calls left at `HttpResponseCode -1` were set to 0 ("no answer recorded");
- the run got `summary.json` with `interrupted: true`, `problems.json` and `files.json`.

**What you do.**
1. Click **Sort files** (files whose records are in OPERA Cloud go to Success, failed ones to Failed;
   the rest stay for the next post). Open the run folder if you want to see `post.log`.
2. Post the same folder again, after a dry run as usual. Records left unfinished are searched in
   OPERA Cloud first and never created twice.
3. Then look at Open steps (`report --open`): what is still waiting, failed or unfinished.

## 2. The post is paused: OPERA Cloud is not answering

Step 5 shows "Paused: OPERA Cloud is not answering" after `pauseAfterErrors` calls in a row (5 by
default) got no answer, a 5xx, 401 or 403. Nothing new starts. When OPERA Cloud answers again (test
the connection in Step 1), click **Resume**; or **Stop**, and post again later. A 401 or 403 that
stays means the OHIP keys: check them before resuming. The CLI waits by itself: it tries every
60 s and stops gracefully after 10 failed tries.

## 3. The tool refuses the job store

The post does not start, and Step 5 shows the store problem and its ways out. Never delete or replace
the store files by hand.

| Problem | Meaning | Way out |
|---|---|---|
| Sync or network folder | The store is on a network drive or in OneDrive or Dropbox, which can copy or lock it while it is written | Move the hotel folder to a local drive (best). Or **Post from here anyway** (CLI `--accept-sync-folder`) |
| Damaged ("job store failed its integrity check") | `quick_check` found damage | **Restore latest backup** (CLI `--restore-store`). Records posted after that backup are found in OPERA Cloud by the next post, not created again |
| Missing ("job store is missing") | No store, or an empty one, but this hotel has posted before | Look for the store first (a moved folder, another `--store`). Then **Restore latest backup**. **Start a new store** (type the hotel code; CLI `--new-store <hotel code>`) only when no backup exists: every record posted before is then unknown to the tool |
| Another store ("another job store posts to this hotel") | A different store, or another copy of the hotel folder, posted to this OPERA Cloud hotel last | Post from the folder that posted last. Only if this store is the right one from now on: **Use this store for the hotel** (type the hotel code; CLI `--adopt-store`) |

Backups are in `runs/backup/` (`store-<run>.db`, one before each post of a used store; the 5 newest
are kept). The files a restore or a new store replaced stay beside the store as
`store.db.aside-<time>`.

## 4. Sent bodies (audit.db) after a crash

Every request body OPERA Cloud accepted is kept in `runs/audit.db`, beside the store (`audit` exports them). Bodies are
written in batches, so after a crash, a kill or a power cut audit.db can miss the last batch: up to 256 bodies, or
the last half second. Nothing is lost for the post: the store's `HttpRequest` still lists every call, and the next post
works from the store, never from audit.db.

**What you see.** `audit` lists those calls with body `body not kept` (or `answer lost (may have reached OPERA Cloud)`
when the call had no answer). Such a run is **not** in `incompleteRuns`: that list only names runs where writing
audit.db failed while the post went on.

**What you do.** Nothing to repair. Never delete, move or copy `audit.db` or its `-wal` file by hand. A restored backup
(**Restore latest backup**) keeps using the same audit.db. After **Start a new store** the next post sets the old
audit.db aside as `audit.db.aside-<time>` (kept, never deleted; `audit` reads only the current audit.db) and starts a new one.

## 5. Rules that prevent most of this

- **One copy of a hotel folder posts.** The tool allows one post per OPERA Cloud hotel at a time on
  this PC ("another post to this hotel is running"). The lock is per PC and Windows user: never post
  to the same hotel from two PCs, or from this tool and the original HRS tool at once.
- **Post exports in the order V5 wrote them.** An older export posted after a newer one overwrites
  the newer data in OPERA Cloud (review M2).
- **Use only an executable from phase 32e or later.** Older builds have no store protection, no
  backup and no recovery (review M8).
- **Keep the PC awake and on power** during a long post. Closing the app asks first and stops after
  the records under way; a Windows shutdown does the same. In the CLI the first Ctrl+C stops
  gracefully, a second one cancels at once.
- **`workers`**: 4 by default; 8 for a batch, at most 12 for a cut-over (decisions.md 2026-11-23).
  If the summary shows unfinished records with 429s, lower it.
