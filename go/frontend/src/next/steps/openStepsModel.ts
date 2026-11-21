// The open steps list (phase 21d): filters on kind and status and a search on the V5 or OPERA
// Cloud ID. Pure, so the panel only draws.
import type { ui } from '../../wailsjs/go/models'

export interface OpenFilter {
  kind: string
  status: string
  text: string
}

export const noOpenFilter: OpenFilter = { kind: '', status: '', text: '' }

export function isFiltered(f: OpenFilter): boolean {
  return !!(f.kind || f.status || f.text.trim())
}

function matches(r: ui.OpenStepRow, f: OpenFilter, skip?: 'kind' | 'status'): boolean {
  if (skip !== 'kind' && f.kind && r.kind !== f.kind) return false
  if (skip !== 'status' && f.status && r.status !== f.status) return false
  const t = f.text.trim().toLowerCase()
  return !t || r.v5Id.toLowerCase().includes(t) || r.cloudId.toLowerCase().includes(t)
}

export function filterRows(rows: ui.OpenStepRow[], f: OpenFilter): ui.OpenStepRow[] {
  return rows.filter((r) => matches(r, f))
}

// facet counts the values of one drop-down under the other filters, in the order of the rows
// (the Go side sorts them by kind as `report --open` does).
export function facet(rows: ui.OpenStepRow[], f: OpenFilter, key: 'kind' | 'status'): Map<string, number> {
  const out = new Map<string, number>()
  for (const r of rows) {
    if (matches(r, f, key)) out.set(r[key], (out.get(r[key]) ?? 0) + 1)
  }
  return out
}

// The status order of the drop-down: what to look at first.
export const statusOrder = ['Failed', 'Unfinished', 'Not started', 'Waiting']

// openLimit is the number of rows the panel draws before "Show all" (phase 32a).
export const openLimit = 200
