// The issue list (phase 23b): errors and Pending are shown; warnings are hidden until "Show
// warnings (N)" and then come last, in the weak style. Pure, so IssueTable only draws.
import type { Issue } from './api'

export type SevFilter = 'all' | 'error' | 'pending' | 'warning'

export interface IssueQuery {
  sev: SevFilter
  q: string
  hideUnread: boolean // hide "not read by the tool" (warnings)
  showWarnings: boolean
  sort: keyof Issue
}

export interface IssueCounts {
  errors: number
  pending: number
  warnings: number
}

// rank orders the severities: what blocks first, then what waits, then the notes.
export function rank(sev: string): number {
  return sev === 'error' ? 0 : sev === 'pending' ? 1 : 2
}

export const isWarning = (i: Issue) => rank(i.severity) === 2

export function countIssues(issues: Issue[]): IssueCounts {
  const c: IssueCounts = { errors: 0, pending: 0, warnings: 0 }
  for (const i of issues) {
    if (i.severity === 'error') c.errors++
    else if (i.severity === 'pending') c.pending++
    else c.warnings++
  }
  return c
}

// issueView returns the rows to show. Warnings come only with showWarnings (a Warnings filter
// without it shows nothing), and always after the errors and Pending, whatever the sort.
export function issueView(issues: Issue[], v: IssueQuery): Issue[] {
  const ql = v.q.toLowerCase()
  const rows = issues
    .filter((i) => v.showWarnings || !isWarning(i))
    .filter((i) => v.sev === 'all' || (v.sev === 'warning' ? isWarning(i) : i.severity === v.sev))
    .filter((i) => !v.hideUnread || !i.problem.startsWith('not read by the tool'))
    .filter((i) => !ql || JSON.stringify(i).toLowerCase().includes(ql))
  const by = (a: Issue, b: Issue) =>
    v.sort === 'severity' ? rank(a.severity) - rank(b.severity) : String(a[v.sort] ?? '').localeCompare(String(b[v.sort] ?? ''))
  return rows.sort((a, b) => Number(isWarning(a)) - Number(isWarning(b)) || by(a, b))
}
