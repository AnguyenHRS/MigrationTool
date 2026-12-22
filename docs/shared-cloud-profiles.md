# One OPERA Cloud profile holding several V5 profiles (builds before phase 61b)

Written 2026-11-29 for migrations run with a build from before phase 48 (commit bdf66a9).
Nothing in this guide calls OHIP by itself: the queries read the local job store only, and
every change in OPERA Cloud is made by the hotel or by the user running the tool. Claude Code
never runs it against a production hotel (CLAUDE.md rules 10 and 11).

## What happened

Before phase 48 the profile match accepted any cloud profile with the same identity, even one
already stamped with another V5 ID (keyword of the type `v5IdKeywordType`). So when V5 held
two profiles with the same identity, the first created the cloud profile and stamped it, and
the second found it, was matched to it and stamped it too. A third did the same, and so on.

The identity of a company-type profile (GROUP, CORPORATE, TRAVEL_AGENT, SOURCE) is little more
than its name, so profiles with the same name and no other contact data are the usual
victims. This follows the match rule of the time (decisions.md 2026-11-13). It was not a coding
error, and phase 48 replaced the rule.

Seen so far:

| Store | Done profiles | Cloud profiles holding 2+ V5 profiles | Kind |
| --- | --- | --- | --- |
| HRSSG-UAT | 263 | 1 (7913008 ← 1747472, 1750467; 2026-11-11) | CORPORATE, same name |
| PDXSIN-UAT | 22,518 | 13 (one holds 5 V5 IDs: 72788781; 2026-11-23/24) | GROUP, same name; one pair from two resorts (PDXSIN, PSMCQ) |
| A production hotel | | one cloud profile with 25 V5 ID keywords | |

## What it did in OPERA Cloud

For one cloud profile P matched by V5 profiles A (the one that created it), B, C, …:

- P carries the V5 ID keyword of every V5 profile in the set.
- Every reservation, block and stay record of A, B, C, … is attached to P, because the job
  store gives P as the cloud ID of each of them.
- The add-only steps of each V5 profile added their data onto P: preferences, negotiated rates,
  commission account, profile routing, relationships, keywords, and an AR account for each
  V5 profile with an AR number.
- With `updateChangedRecords` on, each changed export of A, B or C wrote that profile's
  single-value fields (name, address, language, UDFs) onto P. P therefore shows whichever one
  was updated last.

## How it is handled from phase 48 on

- With `v5IdKeywordType` set, a cloud profile stamped with another V5 ID is no longer taken. The
  profile is created beside it, with the warning "created beside …".
- For the sets already there, the stamp search of A, B and C finds P (their stamps are on it),
  so they stay matched to P until the set is split (Step 2).
- The shared-profile guard (phase 48: profiles with the stamp; phase 47, under review: every
  profile update) refuses to update P. Each run warns "profile P not updated: it also holds the
  V5 profile(s) …", so the V5 profiles stop overwriting one another.
- Until phase 61b (2026-12-22) a set could still form: the keyword is added in a step after the
  create, so a second worker, or a later run after a failed keyword step, could take the new
  profile before it had its keyword. Without `v5IdKeywordType`, same-name profiles still shared
  one cloud profile. From phase 61b on, a cloud profile that the job store holds for another V5
  profile is never taken, with or without the keyword, and the keyword is never added to a
  profile that carries another V5 ID's (the keywords step fails and names both).

**First thing to do on a migration still on an older build:** move to a build of phase 61b or
later, with `v5IdKeywordType` set, before posting more profiles. Every profile posted with the
old build can join a set.

## Step 1: find the sets

### In the job store (local, read-only, no OHIP call)

Run with the hotel's store path. It opens the file read-only.

```python
# python -I find_shared.py <path to store.db>
import sqlite3, sys
db = sqlite3.connect(f"file:{sys.argv[1]}?mode=ro", uri=True)
rows = db.execute("""
    SELECT dst_id, group_concat(src_id, ', '), count(*), min(created_at)
    FROM jobs
    WHERE entity = 'profile' AND step = 'create' AND status = 'done' AND dst_id <> ''
    GROUP BY dst_id HAVING count(*) > 1 ORDER BY count(*) DESC""").fetchall()
print(len(rows), "cloud profiles hold more than one V5 profile")
for cloud, v5, n, first in rows:
    print(f"cloud {cloud}: {n} V5 profiles ({v5}), first matched or created {first}")
    for src, file, created in db.execute("""SELECT src_id, file, created_at FROM jobs
            WHERE entity = 'profile' AND step = 'create' AND dst_id = ? ORDER BY created_at""", (cloud,)):
        print(f"    V5 {src}  {created}  {file}")
```

The first V5 profile listed under each cloud ID (earliest `created_at`) is the one that most
likely created P. A store from before phase 48 does not mark which jobs were matches, so confirm
it in OPERA Cloud (the profile's creation date, and its data compared with that V5 export).

### In OPERA Cloud

The job store only knows its own posts. A set made by another job store (another computer,
another hotel of the chain, a `--new-store` run) only shows in OPERA Cloud: a profile with more
than one keyword of the `v5IdKeywordType` type. The tool has no read-only command for this yet
(see "What the tool still lacks").

## Step 2: split every set

**Rule (user, 2026-11-29): the V5 profile Name ID is the profile's identity. Each V5 ID in a
keyword has exactly one profile in OPERA Cloud, and each OPERA Cloud profile carries at most one
V5 ID keyword.** A cloud profile with several V5 ID keywords is wrong, whatever the V5 profiles
are: different groups or companies that share a name, and also the same guest entered twice in
V5. Every set is split. There is nothing to classify.

OPERA Cloud profiles cannot be deleted, only anonymized, so P stays with A, the V5 profile that
created it: the earliest in the store query, confirmed in OPERA Cloud by P's creation date and
by its data compared with A's V5 export. Each other V5 profile (B, C, …) gets its own profile:

1. **Keep only A's V5 ID keyword on P.** Remove the keywords of B, C, … from P (OPERA Cloud,
   profile P, Keywords). Do not use the Remove keywords tab of Update OPERA Cloud (22c) for this:
   it removes the stamps of every profile in the job store. Done on its own, this already fixes
   any **new** job store (another computer, another hotel, `--new-store`): A is found by its
   keyword on P, B finds no keyword, P is not taken for B because it carries A's keyword, so B
   is created beside P and stamped.
2. **New profile for B in the job store in use.** That store still holds B's create as done with
   cloud ID P, so the tool never searches for B again, and the guard still refuses A's updates
   (it sees B on P in the store). No command resets one record's create yet (below). Until the
   tool can do it, the hotel creates B's profile by hand in OPERA Cloud, with B's V5 ID keyword,
   and the job store is left as it is. **Do not edit the job store by hand.**
3. **Move B's reservations and blocks from P to B's new profile** in OPERA Cloud: the
   reservation's guest or attached profile (group, company, agent), and the block's profile.
   B's reservations are those whose V5 export names B's V5 ID.
4. **Clean P:** remove what B brought onto P (phones, e-mails, addresses, notes, preferences,
   negotiated rates, profile routing, and the AR account created for B's AR number). Compare
   with B's V5 export to see what came from B. Put back A's single-value fields where B's
   update overwrote them. In a chain, look at every hotel: the guard stops only the profile
   update (so no shared-data fill and no local notes from the other hotels), but each hotel's
   preferences, negotiated rates, commission account, profile routing and relationships of B
   are their own steps and still land on P (user, 2026-11-29, option a). Remove them from P
   and add them to B's new profile, for that hotel.
5. **Until the tool can reset B's create:** B's create job stays done with cloud ID P, so the
   tool never searches for B again and takes P for it. A reservation or block of B posted
   after the split is attached to P again and has to be moved by hand too. From phase 48 on,
   the guard stops B's updates from writing onto P. So split only after the last reservation
   and block post of the migration, or once the tool supports it.

## What the tool still lacks (proposal, not built)

A "Split shared profiles" tab in Update OPERA Cloud (internal/update), CSV `V5_PROFILE_ID`:

- **check:** read-only, lists P, the V5 profiles on it and what each one brought.
- **post:**
  - removes its V5 ID keyword from P (the verified 22c `putProfile` removal), unless the hotel
    already did (Step 2.1);
  - resets the listed V5 profile's create job; the next post then creates its own profile and
    stamps it (the phase 48 rules: no keyword found, P carries A's keyword so it is not taken);
  - re-points its reservations and blocks (the reservation update carries the guest list; an
    attached group or company profile needs a working request first, `/ohip-op putReservation`).
- **report:** the sub-records on P that came from it, for the hotel to remove. Profiles cannot
  be deleted, so the tool removes nothing.
- A read-only check that lists OPERA Cloud profiles with more than one V5 ID keyword (catches
  sets from other stores).

This needs a build-plan phase and a UAT proof on HRSSG-UAT (cloud profile 7913008, V5 1747472
and 1750467) before anyone uses it on production.
