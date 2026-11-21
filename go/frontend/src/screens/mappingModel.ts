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

// Problem is one line of the mapping check (docs/cli-contract.md).
export interface Problem {
  code?: string
  file: string
  problem: string
  severity?: string // "error"; a "warning" stops nothing (no check gives one today)
}

// ExportCode is one V5 code an export uses for a mapping file (oxi2ohip mapping codes).
export interface ExportCode {
  cloud: string // what it resolves to now; "" when it does not resolve
  code: string
  count: number
  rule: string // how: explicit, sameCode, asIs, default; "" when it does not resolve
}

// exportNeed counts the export's V5 codes a mapping file does not list: unresolved ones go
// nowhere (a validation error), the others pass only as is or by the default value. A code with
// the same name in OPERA Cloud goes through as it is and is not counted. `listed` is the open
// file's draft or its saved V5 codes (MappingFile.listed), so the count follows unsaved edits;
// without it the export's own rule decides. Pass it: a listed code whose OPERA Cloud code is not
// in the cloud list does not resolve, and without `listed` it would be counted here and again as
// the file's Not found row.
export function exportNeed(codes: ExportCode[], listed?: Set<string>): { unlisted: number; unresolved: number; used: boolean } {
  let unlisted = 0
  let unresolved = 0
  for (const c of codes) {
    if (listed ? listed.has(c.code) : c.rule === 'explicit') continue
    if (c.rule === 'sameCode') continue
    unlisted++
    if (!c.cloud) unresolved++
  }
  return { unlisted, unresolved, used: codes.length > 0 }
}

// notFound lists the file's OPERA Cloud codes that have V5 codes but are missing from the cloud
// list (validation errors). A row whose V5 codes are all excluded (mapping.Excluded, e.g.
// CHECKED IN) is never one: the tool leaves those codes out on purpose (phase 29f).
export function notFound(d: Doc, cloud: { code: string }[], excluded: string[] = []): mapping.Entry[] {
  const known = new Set(cloud.map((c) => c.code))
  const out = new Set(excluded.map((c) => c.trim().toUpperCase()))
  const onlyExcluded = (e: mapping.Entry) => e.v5.every((c) => out.has(c.trim().toUpperCase()))
  return d.collection.filter((e) => e.cloud.trim() && e.v5.length > 0 && !known.has(e.cloud) && !onlyExcluded(e))
}

// listTitle is a mapping file's name as the simple Map step shows it:
// MarketCodesMapping.json → "Market Codes".
export function listTitle(name: string): string {
  return name
    .replace(/\.json$/, '')
    .replace(/Mapping$/, '')
    .replace(/([a-z])([A-Z])/g, '$1 $2')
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
