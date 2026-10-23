// Edits of one mapping file, as pure functions on a copy. The file format stays as it is (hard
// rule 4): `collection` is a list of OPERA Cloud codes, each with the V5 codes sent as it.
import { mapping } from '../wailsjs/go/models'

export type Doc = mapping.Doc

// Row is one V5 code and the OPERA Cloud code it is sent as. A V5 code under two cloud codes
// gives two rows, both marked as a conflict.
export interface Row {
  v5: string
  cloud: string
  conflict: boolean
}

export function rows(d: Doc): Row[] {
  const count = new Map<string, number>()
  d.collection.forEach((e) => e.v5.forEach((c) => count.set(c, (count.get(c) ?? 0) + 1)))
  const out: Row[] = []
  d.collection.forEach((e) => e.v5.forEach((c) => out.push({ v5: c, cloud: e.cloud, conflict: (count.get(c) ?? 0) > 1 })))
  return out.sort((a, b) => a.v5.localeCompare(b.v5) || a.cloud.localeCompare(b.cloud))
}

export function conflicts(d: Doc): Set<string> {
  return new Set(rows(d).filter((r) => r.conflict).map((r) => r.v5))
}

function copy(d: Doc): Doc {
  return structuredClone(d)
}

function entry(d: Doc, cloud: string): mapping.Entry {
  let e = d.collection.find((x) => x.cloud === cloud)
  if (!e) {
    e = { cloud, v5: [] } as unknown as mapping.Entry
    d.collection.push(e)
  }
  return e
}

// setCloud sends each of the V5 codes as `cloud` (from wherever they were; a conflict is
// resolved). A cloud code left without V5 codes stays in the file, as the original files do.
export function setCloud(d: Doc, v5: string[], cloud: string): Doc {
  cloud = cloud.trim()
  const out = copy(d)
  const move = new Set(v5)
  out.collection.forEach((e) => (e.v5 = e.v5.filter((c) => !move.has(c))))
  const target = entry(out, cloud)
  v5.forEach((c) => target.v5.includes(c) || target.v5.push(c))
  return out
}

// parseCodes splits pasted text into codes: one per line, or separated by commas, semicolons or
// tabs (not spaces: some codes contain one).
export function parseCodes(text: string): string[] {
  const seen = new Set<string>()
  return text
    .split(/[\n\r,;\t]+/)
    .map((c) => c.trim())
    .filter((c) => c && !seen.has(c) && seen.add(c))
}

// addCodes maps new V5 codes to `cloud`; codes already mapped anywhere are skipped and returned.
export function addCodes(d: Doc, v5: string[], cloud: string): { doc: Doc; skipped: string[] } {
  const known = new Set(rows(d).map((r) => r.v5))
  const fresh = v5.filter((c) => !known.has(c))
  return { doc: fresh.length ? setCloud(d, fresh, cloud) : d, skipped: v5.filter((c) => known.has(c)) }
}

export function removeV5(d: Doc, v5: string, cloud: string): Doc {
  const out = copy(d)
  const e = out.collection.find((x) => x.cloud === cloud)
  if (e) e.v5 = e.v5.filter((c) => c !== v5)
  return out
}

// renameCloud changes a cloud code; into an existing one, the V5 codes are merged.
export function renameCloud(d: Doc, from: string, to: string): Doc {
  to = to.trim()
  if (!to || to === from) return d
  const out = copy(d)
  const src = out.collection.find((x) => x.cloud === from)
  if (!src) return d
  const dst = out.collection.find((x) => x.cloud === to)
  if (dst) {
    src.v5.forEach((c) => dst.v5.includes(c) || dst.v5.push(c))
    out.collection = out.collection.filter((x) => x !== src)
  } else {
    src.cloud = to
  }
  return out
}

// removeCloud deletes a cloud code; its V5 codes move to `moveTo`, or are dropped when it is "".
export function removeCloud(d: Doc, cloud: string, moveTo: string): Doc {
  const src = d.collection.find((x) => x.cloud === cloud)
  if (!src) return d
  let out = copy(d)
  out.collection = out.collection.filter((x) => x.cloud !== cloud)
  if (moveTo.trim() && src.v5.length) out = setCloud(out, src.v5, moveTo)
  return out
}

export function addCloud(d: Doc, cloud: string): Doc {
  cloud = cloud.trim()
  if (!cloud || d.collection.some((x) => x.cloud === cloud)) return d
  const out = copy(d)
  entry(out, cloud)
  return out
}

// addAsIs maps each new V5 code to the OPERA Cloud code of the same name (for files whose codes
// are the same in both systems); codes already mapped anywhere are skipped and returned.
export function addAsIs(d: Doc, v5: string[]): { doc: Doc; skipped: string[] } {
  const known = new Set(rows(d).map((r) => r.v5))
  let out = d
  const skipped: string[] = []
  v5.forEach((c) => {
    if (known.has(c)) skipped.push(c)
    else out = setCloud(out, [c], c)
  })
  return { doc: out, skipped }
}

// addMissingCloud adds every code of the file's cloud list that the file does not have yet, as
// an OPERA Cloud code without V5 codes (to be filled), and returns how many were added.
export function addMissingCloud(d: Doc, cloud: string[]): { doc: Doc; added: number } {
  const have = new Set(d.collection.map((e) => e.cloud))
  const missing = [...new Set(cloud)].filter((c) => c && !have.has(c))
  if (!missing.length) return { doc: d, added: 0 }
  const out = copy(d)
  missing.forEach((c) => out.collection.push({ cloud: c, v5: [] } as unknown as mapping.Entry))
  return { doc: out, added: missing.length }
}
