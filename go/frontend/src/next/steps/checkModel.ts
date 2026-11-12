// Pure helpers of Step 2 Check (phase 20m): the files that cannot be read, the outcome line,
// the problems grouped for Needs attention, and the progress percent of the one Check.
import type { Issue } from '../../api'
import type { Sorting } from '../../screens/Validate'

// unreadableFiles are the files the offline check could not parse (preflight/offline.go:
// entity "file"); with one of them the online part does not start.
export function unreadableFiles(issues: Issue[]): string[] {
  return [...new Set(issues.filter((i) => i.entity === 'file' && i.severity === 'error').map((i) => i.file ?? ''))]
}

// checkPercent maps a "check" event of one run onto the one bar (20w): offline 0–30 and online
// 30–100, or offline alone 0–100. The bands follow each other, so the bar never goes back.
export function checkPercent(percent: number, part: 'offline' | 'online', offlineOnly: boolean): number {
  const p = Math.max(0, Math.min(100, percent))
  if (part === 'offline') return offlineOnly ? p : Math.round(p * 0.3)
  return 30 + Math.round(p * 0.7)
}

export function plural(n: number, one: string, many = one + 's'): string {
  return `${n} ${n === 1 ? one : many}`
}

// outcomeLine is the one line that says how the online check sorted the files.
export function outcomeLine(s: Sorting): string {
  if (s.unsorted) return 'The files are not sorted: a problem names no file, so the Post gate stays closed.'
  const n = (o: string) => s.top.filter((f) => f.outcome === o).length
  const parts = [`${n('Ready')} Ready`]
  if (n('Failed')) parts.push(`${n('Failed')} Failed`)
  if (n('Ignore')) parts.push(`${n('Ignore')} Ignore`)
  if (n('Update')) parts.push(`${n('Update')} Update`)
  const below = s.below ? ` (${plural(s.below, 'file')} in subfolders, not sorted)` : ''
  return parts.join(' · ') + below
}

export type GroupKind = 'map' | 'unread' | 'other'

export interface Group {
  key: string
  kind: GroupKind
  title: string // the mapping file, or the problem with its codes taken out
  codes: string[] // map: the V5 codes without an OPERA Cloud code
  files: number
  records: number
  first: Issue // the example Explain asks about
  fix: string
}

// The resolver's errors (mapping/resolve.go) and the catalogue's: the fix is in Step 3.
const mapProblem = /([\w.-]+\.json): V5 code "([^"]*)".*(no mapping|several cloud codes)/
const cloudList = /cloud code not in the cloud list|defaultValue not in the cloud list|mapping file/

// Known kinds get their own fix; everything else the general one.
const fixes: [RegExp, string][] = [
  [/not enough rooms/, 'Open rooms for these nights in OPERA Cloud, or change the reservations in V5 and export again, then Check again.'],
  [/^card |token/, 'Add the card tokens to the token file of this hotel (tokens.csv), then Check again.'],
  [/block not found/, 'Put the block’s file in the export or post the block first, then Check again.'],
  [/^same .* as /, 'Keep one file of this record in the folder (remove the other), then Check again.'],
  [/not UTF-8/, 'Check the special characters of these records in OPERA Cloud after the post.'],
]
const generalFix = 'Correct it in V5 and export again, or in OPERA Cloud, then Check again.'

// shape takes the codes, file names and numbers out of a problem, so the same problem of many
// records is one group.
function shape(problem: string): string {
  return problem
    .replace(/"[^"]*"/g, '"…"')
    .replace(/\S+\.xml\b/gi, 'a file')
    .replace(/\d+/g, '#')
}

// groupErrors groups the errors of a check for Needs attention: codes without mapping per
// mapping file first, then the files that cannot be read, then the rest by problem, largest first.
export function groupErrors(issues: Issue[]): Group[] {
  const groups = new Map<string, Group & { fileSet: Set<string>; recSet: Set<string>; codeSet: Set<string> }>()
  const add = (key: string, kind: GroupKind, title: string, fix: string, i: Issue, code?: string) => {
    let g = groups.get(key)
    if (!g) {
      g = { key, kind, title, codes: [], files: 0, records: 0, first: i, fix, fileSet: new Set(), recSet: new Set(), codeSet: new Set() }
      groups.set(key, g)
    }
    if (i.file) g.fileSet.add(i.file.toLowerCase())
    if (i.srcId) g.recSet.add(i.entity + ':' + i.srcId)
    if (code) g.codeSet.add(code)
  }
  for (const i of issues) {
    if (i.severity !== 'error') continue
    const m = mapProblem.exec(i.problem)
    if (m) {
      add('map:' + m[1], 'map', m[1], 'Map codes', i, m[2] || i.code)
    } else if (cloudList.test(i.problem)) {
      add('map:' + shape(i.problem), 'map', i.problem, 'Map codes', i, i.code)
    } else if (i.entity === 'file') {
      add('unread', 'unread', 'Files that cannot be read', 'Fix or remove these files (export them again from V5), then Check again.', i)
    } else {
      const fix = fixes.find(([re]) => re.test(i.problem))?.[1] ?? generalFix
      add('other:' + i.entity + ':' + shape(i.problem), 'other', shape(i.problem), fix, i)
    }
  }
  const order: Record<GroupKind, number> = { map: 0, unread: 1, other: 2 }
  return [...groups.values()]
    .map(({ fileSet, recSet, codeSet, ...g }) => ({ ...g, files: fileSet.size, records: recSet.size, codes: [...codeSet].sort() }))
    .sort((a, b) => order[a.kind] - order[b.kind] || b.files - a.files || a.title.localeCompare(b.title))
}

// explainGroup asks the assistant about a group, with its first problem to look up.
export function explainGroup(g: Group): string {
  const i = g.first
  return [
    `Explain this problem of the V5 files (${plural(g.files, 'file')}, ${plural(g.records, 'record')}) and what I should fix, and where in the app:`,
    `- example file: ${i.file || '(none)'}`,
    `- record: ${i.entity || ''} ${i.srcId || ''}`.trimEnd(),
    `- field: ${i.field || '(none)'}`,
    `- code: ${i.code || '(none)'}`,
    `- problem: ${i.problem}`,
    'Look at the record with read_xml (masked) and at the mapping or the OHIP specification (search_specs) if that helps. If a mapping would fix it, suggest it with propose_mapping.',
  ].join('\n')
}
