// Reservation tracking (phases 20f, 20o): every reservation of the V5 future reservations
// extract followed into OPERA Cloud. `monitor reservations` compares the extract with the job
// store and the saved read-back, offline; "Read back again" adds --refresh, which reads OPERA
// Cloud by arrival range with GETs only. The monitor never posts: each reservation says what to
// do and links to the migration step that does it (changes reach OPERA Cloud through a new OXI
// export). 20o (rules of phases 20l–20s): the extract on one line with Change, the older one
// under More V5 files; Compare runs by itself once per extract, older extract and round; one
// outcome line with the age of the read; Need attention first, a row opens its comparison in
// place; the rest under Details. The extract is the hotel's one extract, also read by
// Availability balance and Verify (Go: extractFile).
import { Fragment, useEffect, useRef, useState } from 'react'
import { App, errorText, EventsOn, failure, output, Result } from '../../api'
import { Disclose, Hint, Pill, type Tone } from '../parts'

type Kind = 'missing' | 'differs' | 'share' | 'extra' | 'cancelled'
export type Link = 'post' | 'map' | 'review' | 'check' | 'cloud'

interface Field {
  name: string
  v5: string
  oc: string
  same: boolean
}
interface Row {
  kind: Kind
  v5Id?: string
  v5Confirmation?: string
  ocId?: string
  ocConfirmation?: string
  arrival: string
  departure: string
  roomType: string
  issue: string
  next: string
  link: Link
  fields: Field[]
}
interface Change {
  id: string
  confirmation?: string
  arrival: string
  fields?: string[]
}
interface TrackOut {
  firstArrival: string
  lastArrival: string
  resorts: string[]
  summary: { inExtract: number; cancelledInV5: number; posted: number; readBackOk: number; notReadBack: number; needAttention: number; byKind: Record<Kind, number> }
  months: { month: string; count: number; attention: number }[]
  rows: Row[]
  readback: { from: string; to: string; readAt: string; count: number }[]
  since?: { new: Change[]; changed: Change[]; cancelled: Change[] }
  out: string
  run?: string
}

const kinds: Record<Kind, string> = {
  missing: 'Not posted',
  differs: 'Discrepancy',
  share: 'Share not joined',
  extra: 'Only in OPERA Cloud',
  cancelled: 'Cancelled in V5',
}
const kindOrder: Kind[] = ['missing', 'differs', 'share', 'extra', 'cancelled']
const kindTone: Record<Kind, string> = { missing: 'k-missing', differs: 'k-differs', share: 'k-share', extra: 'k-extra', cancelled: 'k-cancel' }
const linkLabel: Record<Link, string> = {
  post: 'Go to Step 5 Post',
  map: 'Go to Step 3 Map',
  review: 'Go to Step 4 Review',
  check: 'Go to Step 2 Check',
  cloud: '',
}

const monthNames = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
// day is "26 Sep 2024" (no year: "26 Sep").
function day(d: string, year = true): string {
  const [y, m, dd] = d.split('-')
  if (!y || !m || !dd) return d || '—'
  return dd + ' ' + monthNames[Number(m) - 1] + (year ? ' ' + y : '')
}
function stay(r: { arrival: string; departure: string }): string {
  if (!r.departure) return day(r.arrival)
  return day(r.arrival, r.arrival.slice(0, 4) !== r.departure.slice(0, 4)) + ' – ' + day(r.departure)
}
function monthLabel(m: string): string {
  const [y, mm] = m.split('-')
  return monthNames[Number(mm) - 1] + ' ' + y.slice(2)
}
function readTime(at: string): string {
  const d = new Date(at)
  return isNaN(d.getTime()) ? at : d.toLocaleString(undefined, { day: '2-digit', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' })
}
// age is how long ago OPERA Cloud was read: "12 minutes ago", "3 hours ago", "2 days ago".
function age(at: string, now = Date.now()): string {
  const t = new Date(at).getTime()
  if (isNaN(t)) return at
  const min = Math.max(0, Math.round((now - t) / 60000))
  if (min < 1) return 'just now'
  const unit = (v: number, u: string) => v + ' ' + u + (v === 1 ? '' : 's') + ' ago'
  if (min < 60) return unit(min, 'minute')
  const h = Math.round(min / 60)
  if (h < 48) return unit(h, 'hour')
  return unit(Math.round(h / 24), 'day')
}
const n = (x: number) => x.toLocaleString('en-US')
const base = (p: string) => p.split(/[\\/]/).pop() ?? p
const rowKey = (r: Row) => r.kind + (r.v5Id ?? '') + '|' + (r.ocId ?? '')

// The filters of Need attention (20o): one drop-down per facet ("" = all) and a search on the
// confirmation numbers and IDs. Hundreds of rows are common on a real hotel.
interface Filters {
  kind: string
  link: string
  month: string
  roomType: string
  text: string
}
type FacetKey = Exclude<keyof Filters, 'text'>
const noFilters: Filters = { kind: '', link: '', month: '', roomType: '', text: '' }
const filtered = (f: Filters) => Object.values(f).some((v) => v !== '')
const linkOrder: Link[] = ['check', 'map', 'review', 'post', 'cloud']
const facetValue: Record<FacetKey, (r: Row) => string> = {
  kind: (r) => r.kind,
  link: (r) => r.link,
  month: (r) => r.arrival.slice(0, 7),
  roomType: (r) => r.roomType || '—',
}
const byOrder = (order: string[]) => (a: string, b: string) => order.indexOf(a) - order.indexOf(b)
const facets: { key: FacetKey; label: string; text: (v: string) => string; sort: (a: string, b: string) => number }[] = [
  { key: 'kind', label: 'Issue', text: (v) => kinds[v as Kind] ?? v, sort: byOrder(kindOrder) },
  { key: 'link', label: 'Next step', text: (v) => (v === 'cloud' ? 'In OPERA Cloud' : linkLabel[v as Link]?.replace('Go to ', '') ?? v), sort: byOrder(linkOrder) },
  { key: 'month', label: 'Arrival month', text: (v) => (/^\d{4}-\d{2}$/.test(v) ? monthLabel(v) : v || '—'), sort: (a, b) => a.localeCompare(b) },
  { key: 'roomType', label: 'Room type', text: (v) => v, sort: (a, b) => a.localeCompare(b) },
]
function matches(r: Row, f: Filters, skip?: FacetKey): boolean {
  for (const k of Object.keys(facetValue) as FacetKey[]) {
    if (k !== skip && f[k] && facetValue[k](r) !== f[k]) return false
  }
  const q = f.text.trim().toLowerCase()
  return !q || [r.v5Confirmation, r.v5Id, r.ocConfirmation, r.ocId].some((x) => x?.toLowerCase().includes(q))
}
function filterRows(rows: Row[], f: Filters): Row[] {
  return rows.filter((r) => matches(r, f))
}
// facet counts the rows per value of one drop-down, with the other filters applied, so an
// option's count is the number of rows it shows.
function facet(rows: Row[], f: Filters, key: FacetKey): Map<string, number> {
  const m = new Map<string, number>()
  for (const r of rows) {
    if (!matches(r, f, key)) continue
    const v = facetValue[key](r)
    m.set(v, (m.get(v) ?? 0) + 1)
  }
  return m
}

type Situation = 'comparing' | 'stopped' | 'failed' | 'done' | 'waiting'

export default function Tracking(props: { active: boolean; round: number; onGo: (link: Link) => void; onAvailability: () => void }) {
  const [extract, setExtract] = useState('')
  const [since, setSince] = useState('')
  const [loaded, setLoaded] = useState(false)
  const [t, setT] = useState<TrackOut>()
  const [f, setF] = useState<Filters>(noFilters)
  const [open, setOpen] = useState('') // rowKey of the reservation compared in place
  const [busy, setBusy] = useState('')
  const [err, setErr] = useState('')
  const [stopped, setStopped] = useState(false)
  const [lines, setLines] = useState<string[]>([])
  const listening = useRef(false)
  const stopRef = useRef(false)
  useEffect(() => EventsOn('log', (l: string) => listening.current && setLines((ls) => [...ls, l])), [])

  useEffect(() => {
    App.TrackingFiles()
      .then(([e, s]) => {
        setExtract(e ?? '')
        setSince(s ?? '')
      })
      .catch(() => undefined)
      .finally(() => setLoaded(true))
  }, [])
  useEffect(() => {
    if (!loaded) return
    App.SetTrackingFiles(extract, since).catch(() => undefined)
  }, [extract, since, loaded])
  // The extract is shared with Availability balance (until 20p it can be changed there too):
  // read it again when the tab opens, so both screens compare the same file.
  useEffect(() => {
    if (!props.active || !loaded) return
    App.TrackingFiles()
      .then(([e]) => setExtract(e ?? ''))
      .catch(() => undefined)
  }, [props.active, loaded])

  const run = async (label: string, f: () => Promise<Result>) => {
    setBusy(label)
    setErr('')
    setStopped(false)
    stopRef.current = false
    setLines([])
    listening.current = true
    try {
      const r = await f()
      const stop = failure(r)
      if (stopRef.current) setStopped(true)
      else if (stop) setErr(stop)
      else {
        setT(output<TrackOut>(r))
        setOpen('')
      }
    } catch (e) {
      if (stopRef.current) setStopped(true)
      else setErr(errorText(e))
    }
    listening.current = false
    setBusy('')
  }
  const compare = () => run('Comparing', () => App.Tracking(extract, since))
  const refresh = () => run('Reading OPERA Cloud', () => App.TrackingRefresh(extract, since))
  const stop = () => {
    stopRef.current = true
    App.Cancel()
  }
  // Compare (offline, no cloud call) runs by itself once for the same extract, older extract
  // and round: when the tab opens with an extract, when a file is chosen or changed, and again
  // after a new round (a post ended, another folder, phase 20u). A failure waits for the button.
  const ranFor = useRef('')
  useEffect(() => {
    const key = extract + '|' + since + '|' + props.round
    if (props.active && loaded && extract && !busy && ranFor.current !== key) {
      ranFor.current = key
      compare()
    }
  }, [props.active, loaded, extract, since, props.round, busy])

  const pick = async (current: string, set: (p: string) => void, title: string) => {
    try {
      const p = await App.OpenExtract(title, current || extract)
      if (p) set(p)
    } catch (e) {
      setErr(errorText(e))
    }
  }

  const s = t?.summary
  const lastRead = t?.readback.length ? t.readback[t.readback.length - 1] : undefined
  const allRows = t?.rows ?? []
  const rows = filterRows(allRows, f)
  const setFilter = (key: keyof Filters, v: string) => {
    setF((cur) => ({ ...cur, [key]: v }))
    setOpen('')
  }
  const situation: Situation = busy ? 'comparing' : stopped ? 'stopped' : err ? 'failed' : t ? 'done' : 'waiting'
  const outcomeTone: Tone = !s ? 'idle' : s.needAttention ? 'bad' : s.notReadBack ? 'warn' : 'ok'
  const outcomePill = !s ? '' : s.needAttention ? 'Needs attention' : s.notReadBack ? 'Not all read back' : 'All the same'
  const compareBtn = (label = 'Compare again') => (
    <button type="button" className="n-btn" onClick={compare} title="Compare the extract with the job store and the saved read-back. No cloud call.">
      {label}
    </button>
  )

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <h1>
        Reservation tracking
        <Hint text="Every future reservation from the V5 extract, followed until it is in OPERA Cloud with the same dates, room type, block and status. The extract is the hotel's one extract: Availability balance and Verify read the same file." />
      </h1>

      <section className="n-card" aria-live="polite">
        <div className="n-row">
          <span className="n-dim">V5 extract</span>
          {extract ? (
            <span className="mono" title={extract}>
              {base(extract)}
            </span>
          ) : (
            <span>Choose the V5 future reservations extract (.xlsx or .csv; the guest columns are not read).</span>
          )}
          <button type="button" className={'n-btn' + (extract ? '' : ' primary')} disabled={!!busy} onClick={() => pick(extract, setExtract, 'V5 future reservations extract')}>
            {extract ? 'Change' : 'Choose…'}
          </button>
        </div>
        {extract && situation === 'comparing' && (
          <div className="n-row">
            <Pill tone="idle">{busy}…</Pill>
            <span className="n-dim mono">{lines[lines.length - 1] ?? (busy === 'Comparing' ? 'Reading the extract' : 'Reading OPERA Cloud (GETs only)')}</span>
            <button type="button" className="n-btn" onClick={stop} title="Stops the comparison; nothing is sent">
              Stop
            </button>
          </div>
        )}
        {extract && situation === 'stopped' && (
          <div className="n-row">
            <Pill tone="warn">Stopped</Pill>
            <span>The comparison was stopped.</span>
            {compareBtn('Compare')}
          </div>
        )}
        {extract && situation === 'failed' && (
          <div className="n-row">
            <Pill tone="bad">Could not compare</Pill>
            <span>{err}</span>
            {compareBtn()}
          </div>
        )}
        {extract && situation === 'waiting' && <div className="n-row">{compareBtn('Compare')}</div>}
        {extract && situation === 'done' && s && (
          <>
            <div className="n-row">
              <Pill tone={outcomeTone}>{outcomePill}</Pill>
              <span>
                {n(s.inExtract)} in the extract · {n(s.readBackOk)} in OPERA Cloud and the same · {n(s.needAttention)} need attention
              </span>
            </div>
            <div className="n-row">
              <span className="n-dim" title={lastRead ? readTime(lastRead.readAt) : undefined}>
                {lastRead ? 'OPERA Cloud read ' + age(lastRead.readAt) : 'OPERA Cloud not read yet'}
                {s.notReadBack > 0 && ' · ' + n(s.notReadBack) + ' posted reservation' + (s.notReadBack === 1 ? '' : 's') + ' not read back yet'}
              </span>
              <button
                type="button"
                className={'n-btn' + (!lastRead || s.notReadBack ? ' primary' : '')}
                onClick={refresh}
                title="Read every reservation arriving in the extract's dates from OPERA Cloud (GETs only), save it, then compare. Nothing is sent."
              >
                Read back again
              </button>
            </div>
          </>
        )}
        {!extract && err && <div className="n-msg err">{err}</div>}
      </section>

      {situation === 'done' && s && s.needAttention > 0 && (
        <section className="n-card">
          <h2>
            Need attention ({n(s.needAttention)})
            <Hint text="Pick a reservation to compare V5 with OPERA Cloud field by field and see the next step. Each one changes the room type balance, so it also shows on Availability balance." />
          </h2>
          <div className="n-row n-form" role="group" aria-label="Filter" style={{ maxWidth: 'none', alignItems: 'flex-end' }}>
            {facets.map((fc) => {
              const counts = facet(allRows, f, fc.key)
              const values = [...counts.keys()]
              if (f[fc.key] && !counts.has(f[fc.key])) values.push(f[fc.key]) // kept, with 0
              values.sort(fc.sort)
              return (
                <label key={fc.key}>
                  {fc.label}
                  <select value={f[fc.key]} onChange={(e) => setFilter(fc.key, e.target.value)}>
                    <option value="">All ({n([...counts.values()].reduce((a, b) => a + b, 0))})</option>
                    {values.map((v) => (
                      <option key={v} value={v}>
                        {fc.text(v)} ({n(counts.get(v) ?? 0)})
                      </option>
                    ))}
                  </select>
                </label>
              )
            })}
            <label>
              V5 or OPERA Cloud conf.
              <input type="search" value={f.text} placeholder="Contains…" onChange={(e) => setFilter('text', e.target.value)} />
            </label>
            <span className="n-dim" style={{ alignSelf: 'center' }}>
              Showing {n(rows.length)} of {n(allRows.length)}
            </span>
            {filtered(f) && (
              <button type="button" className="n-btn" onClick={() => (setF(noFilters), setOpen(''))}>
                Clear filters
              </button>
            )}
          </div>
          {rows.length === 0 ? (
            <p>Nothing here.</p>
          ) : (
            <div className="n-tablebox">
              <table className="n-table">
                <thead>
                  <tr>
                    <th>V5 conf.</th>
                    <th>OPERA Cloud conf.</th>
                    <th>Stay</th>
                    <th>Room type</th>
                    <th>Issue</th>
                    <th>Next step</th>
                  </tr>
                </thead>
                <tbody>
                  {rows.map((r) => {
                    const k = rowKey(r)
                    const isOpen = open === k
                    const toggle = () => setOpen(isOpen ? '' : k)
                    return (
                      <Fragment key={k}>
                        <tr className={isOpen ? 'sel' : ''} onClick={toggle} style={{ cursor: 'pointer' }}>
                          <td className="mono">
                            <button
                              type="button"
                              className="n-linkbtn"
                              aria-expanded={isOpen}
                              onClick={(e) => {
                                e.stopPropagation()
                                toggle()
                              }}
                              aria-label={'Compare ' + (r.v5Confirmation || r.v5Id || r.ocConfirmation)}
                            >
                              {r.v5Confirmation || r.v5Id || '—'}
                            </button>
                          </td>
                          <td className="mono">{r.ocConfirmation || r.ocId || '—'}</td>
                          <td style={{ whiteSpace: 'nowrap' }}>{stay(r)}</td>
                          <td className="mono">{r.roomType || '—'}</td>
                          <td>
                            <span className={'n-kind ' + kindTone[r.kind]}>{kinds[r.kind]}</span> {r.issue}
                          </td>
                          <td>{r.link === 'cloud' ? 'In OPERA Cloud' : linkLabel[r.link].replace('Go to ', '')}</td>
                        </tr>
                        {isOpen && (
                          <tr>
                            <td colSpan={6}>
                              <Compare r={r} onGo={props.onGo} onAvailability={props.onAvailability} />
                            </td>
                          </tr>
                        )}
                      </Fragment>
                    )
                  })}
                </tbody>
              </table>
            </div>
          )}
        </section>
      )}

      <Disclose label="More V5 files" title="An older extract shows what V5 added, changed and cancelled since then">
        <div className="n-row">
          <span className="n-dim">Older extract</span>
          <span className={since ? 'mono' : 'n-dim'} title={since}>
            {since ? base(since) : 'None (optional)'}
          </span>
          <button type="button" className="n-btn" disabled={!!busy || !extract} onClick={() => pick(since, setSince, 'Older V5 future reservations extract')}>
            {since ? 'Change' : 'Choose…'}
          </button>
          {since && (
            <button type="button" className="n-btn" disabled={!!busy} onClick={() => setSince('')}>
              Clear
            </button>
          )}
        </div>
        <p className="n-dim">It shows what V5 added, changed and cancelled since it was taken (Details, V5 is still taking bookings). Both files are remembered for this hotel.</p>
      </Disclose>

      {t && s && (
        <Disclose label="Details">
          <h3>
            Where every reservation is
            <Hint text="In the V5 extract: its reservations that are not cancelled. Posted: created in OPERA Cloud by the tool. Read back, no discrepancy: found in OPERA Cloud with the same arrival, departure, room type, rate code, block and status. Need attention: not posted, different, share not joined, only in OPERA Cloud, or cancelled in V5 but still active in OPERA Cloud." />
          </h3>
          <Stages s={s} />
          {s.cancelledInV5 > 0 && <p>{n(s.cancelledInV5)} cancelled in V5</p>}
          {s.needAttention > 0 && (
            <p>
              <a href="#" onClick={(e) => (e.preventDefault(), props.onAvailability())}>
                See the effect on Availability balance
              </a>
            </p>
          )}

          <h3>
            By arrival month
            <Hint text="Red = needs attention. Arrivals soonest first matter most." />
          </h3>
          <Months months={t.months} />

          <h3>
            V5 is still taking bookings
            <Hint text="Choose an older extract under More V5 files to see what V5 added, changed and cancelled since then. The monitor only reports them. They reach OPERA Cloud through a new OXI export from V5: put it in the migration folder, then Check and Post (changed reservations with Update changed records on, cancellations with Cancel reservations on)." />
          </h3>
          {t.since ? (
            <>
              <p>Since {base(since)}:</p>
              <div className="n-row">
                <Pill tone="ok">{n(t.since.new.length)} new</Pill>
                <Pill tone="warn">{n(t.since.changed.length)} changed</Pill>
                <Pill tone="bad">{n(t.since.cancelled.length)} cancelled</Pill>
              </div>
              <SinceList since={t.since} />
              <div className="n-row">
                <button type="button" className="n-btn" onClick={() => props.onGo('check')}>
                  Go to Step 2 Check
                </button>
              </div>
            </>
          ) : (
            <p className="n-dim">No older extract chosen (More V5 files).</p>
          )}

          <h3>This comparison</h3>
          <div className="n-dim" style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
            <span>Arrivals {stay({ arrival: t.firstArrival, departure: t.lastArrival })}</span>
            {t.resorts.length > 0 && <span>Resort {t.resorts.join(', ')}</span>}
            {lastRead && <span>OPERA Cloud read {readTime(lastRead.readAt)}</span>}
            <span title={t.out}>Files in {t.out}</span>
          </div>
          {lines.length > 0 && (
            <>
              <h3>Log</h3>
              <pre className="mono n-dim" style={{ whiteSpace: 'pre-wrap', margin: 0 }}>
                {lines.join('\n')}
              </pre>
            </>
          )}
        </Disclose>
      )}
    </div>
  )
}

function Stages(props: { s: TrackOut['summary'] }) {
  const s = props.s
  const total = Math.max(1, s.inExtract)
  const stages: { label: string; value: number; cls: string }[] = [
    { label: 'In the V5 extract', value: s.inExtract, cls: 'st-in' },
    { label: 'Posted to OPERA Cloud', value: s.posted, cls: 'st-posted' },
    { label: 'Read back, no discrepancy', value: s.readBackOk, cls: 'st-ok' },
    { label: 'Need attention', value: s.needAttention, cls: 'st-bad' },
  ]
  return (
    <div className="n-stages">
      {stages.map((st) => (
        <div key={st.label} className="n-stage-row">
          <span>{st.label}</span>
          <div className="n-stage-track" aria-hidden="true">
            <div className={'n-stage-bar ' + st.cls} style={{ width: Math.min(100, (st.value / total) * 100) + '%' }} />
          </div>
          <span className="n-tile-n mono" style={{ fontSize: 15, textAlign: 'right' }}>
            {n(st.value)}
          </span>
        </div>
      ))}
    </div>
  )
}

function Months(props: { months: TrackOut['months'] }) {
  const max = Math.max(1, ...props.months.map((m) => m.count + 0))
  const maxBad = Math.max(1, ...props.months.map((m) => m.attention))
  return (
    <div className="n-months" role="img" aria-label={props.months.map((m) => monthLabel(m.month) + ' ' + m.count + ' arrivals, ' + m.attention + ' need attention').join('; ')}>
      {props.months.map((m) => (
        <div key={m.month} className="n-month">
          <span className="n-dim mono">
            {n(m.count)}
            {m.attention ? ' · ' + m.attention : ''}
          </span>
          <div className="n-month-bar" style={{ height: Math.max(2, (m.count / max) * 120) }}>
            <div className="n-month-bad" style={{ height: m.attention ? Math.max(4, (m.attention / maxBad) * 14) : 0 }} />
          </div>
          <span className="n-dim">{monthLabel(m.month)}</span>
        </div>
      ))}
    </div>
  )
}

function SinceList(props: { since: NonNullable<TrackOut['since']> }) {
  const all = [
    ...props.since.new.map((c) => ({ c, what: 'new' })),
    ...props.since.changed.map((c) => ({ c, what: 'changed: ' + (c.fields ?? []).join(', ') })),
    ...props.since.cancelled.map((c) => ({ c, what: c.fields?.length ? c.fields.join(', ') : 'cancelled' })),
  ]
  if (all.length === 0) return <p>No change.</p>
  return (
    <details>
      <summary className="n-dim" style={{ cursor: 'pointer' }}>
        Show the {n(all.length)} reservations
      </summary>
      <div className="n-tablebox" style={{ maxHeight: 280 }}>
        <table className="n-table">
          <thead>
            <tr>
              <th>V5 conf.</th>
              <th>Arrival</th>
              <th>Change</th>
            </tr>
          </thead>
          <tbody>
            {all.map(({ c, what }) => (
              <tr key={c.id + what}>
                <td className="mono">{c.confirmation || c.id}</td>
                <td>{day(c.arrival)}</td>
                <td>{what}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </details>
  )
}

// Compare is one reservation, V5 against OPERA Cloud field by field, with its next step; it
// opens in place under its row.
function Compare(props: { r: Row; onGo: (l: Link) => void; onAvailability: () => void }) {
  const r = props.r
  const tone: Tone = r.kind === 'extra' ? 'idle' : r.kind === 'differs' || r.kind === 'share' ? 'warn' : 'bad'
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 10, padding: '4px 0 8px' }}>
      <table className="n-table">
        <thead>
          <tr>
            <th>Field</th>
            <th>V5 extract</th>
            <th>OPERA Cloud</th>
            <th />
          </tr>
        </thead>
        <tbody>
          {r.fields.map((f) => {
            const none = f.v5 === '—' && f.oc === '—'
            const ok = f.same || none
            const absent = f.oc === '—' && (r.kind === 'missing' || f.v5 === '—')
            return (
              <tr key={f.name}>
                <td>{f.name}</td>
                <td className="mono">{f.name === 'Arrival' || f.name === 'Departure' ? (f.v5 === '—' ? '—' : day(f.v5)) : f.v5}</td>
                <td className={'mono' + (ok || absent ? '' : ' n-diff')}>{f.name === 'Arrival' || f.name === 'Departure' ? (f.oc === '—' ? '—' : day(f.oc)) : f.oc}</td>
                <td>{ok ? <Pill tone="ok">Same</Pill> : absent ? <Pill tone="idle">Not in OPERA Cloud</Pill> : <Pill tone="bad">Discrepancy</Pill>}</td>
              </tr>
            )
          })}
        </tbody>
      </table>
      <p>
        <Pill tone={tone}>{r.issue}</Pill>
      </p>
      <div className="n-next">
        <strong>Next step</strong>
        <span>{r.next}</span>
      </div>
      <div className="n-row">
        {r.link !== 'cloud' && (
          <button type="button" className="n-btn primary" onClick={() => props.onGo(r.link)}>
            {linkLabel[r.link]}
          </button>
        )}
        <button type="button" className="n-btn" onClick={props.onAvailability}>
          See the effect on availability
        </button>
      </div>
    </div>
  )
}
