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
// 20z: laid out as the Reservation tracking artboard of the user's mock-up, with the banner and
// metric cards of Availability balance (Reservations Comparison, Refresh from OPERA Cloud with the
// read time at the top right, the figures, the extract); this comparison (the extract's saved
// time, arrivals, resort, the files) under the title, one line each; V5 is still taking bookings (with the older extract) open; no By
// arrival month; Need attention keeps its drop-down filters. The buttons still open migration
// steps (nothing is posted here) and a comparison still opens under its row.
import { Fragment, useEffect, useRef, useState } from 'react'
import { App, errorText, EventsOn, failure, output, Result } from '../../api'
import { AboutLine, Disclose, Hint, Pill, savedAt, useFileTimes, type Tone } from '../parts'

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
  byHand?: boolean // made by hand in OPERA Cloud and told to the job store (phase 23d)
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
  summary: {
    inExtract: number
    cancelledInV5: number
    posted: number
    readBackOk: number
    notReadBack: number
    needAttention: number
    byKind: Record<Kind, number>
    byHand?: number // posted reservations resolved by hand (phase 23d)
  }
  months: { month: string; count: number; attention: number }[]
  rows: Row[]
  readback: { from: string; to: string; readAt: string; count: number }[]
  since?: { new: Change[]; changed: Change[]; cancelled: Change[] }
  out: string
  run?: string
  // The extract column the reservations were linked on (phase 37h).
  key?: { column: string; setting: string; byResvNameId: number; byConfirmation: number; posted: number; warning?: string }
}

const kinds: Record<Kind, string> = {
  missing: 'Not posted',
  differs: 'Discrepancy',
  share: 'Share not joined',
  extra: 'Only in OPERA Cloud',
  cancelled: 'Cancelled in V5',
}
const kindOrder: Kind[] = ['missing', 'differs', 'share', 'extra', 'cancelled']
const kindTone: Record<Kind, string> = {
  missing: 'k-missing',
  differs: 'k-differs',
  share: 'k-share',
  extra: 'k-extra',
  cancelled: 'k-cancel',
}
export const linkLabel: Record<Link, string> = {
  post: 'Go to Step 5 Post',
  map: 'Go to Step 3 Map',
  review: 'Go to Step 4 Review',
  check: 'Go to Step 2 Check',
  cloud: '',
}

const monthNames = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
// day is "26 Sep 2024" (no year: "26 Sep").
export function day(d: string, year = true): string {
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
  return isNaN(d.getTime())
    ? at
    : d.toLocaleString(undefined, {
        day: '2-digit',
        month: 'short',
        year: 'numeric',
        hour: '2-digit',
        minute: '2-digit',
      })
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
const noFilters: Filters = {
  kind: '',
  link: '',
  month: '',
  roomType: '',
  text: '',
}
const filtered = (f: Filters) => Object.values(f).some((v) => v !== '')
const linkOrder: Link[] = ['check', 'map', 'review', 'post', 'cloud']
const facetValue: Record<FacetKey, (r: Row) => string> = {
  kind: (r) => r.kind,
  link: (r) => r.link,
  month: (r) => r.arrival.slice(0, 7),
  roomType: (r) => r.roomType || '—',
}
const byOrder = (order: string[]) => (a: string, b: string) => order.indexOf(a) - order.indexOf(b)
const facets: {
  key: FacetKey
  label: string
  text: (v: string) => string
  sort: (a: string, b: string) => number
}[] = [
  {
    key: 'kind',
    label: 'Issue',
    text: (v) => kinds[v as Kind] ?? v,
    sort: byOrder(kindOrder),
  },
  {
    key: 'link',
    label: 'Next step',
    text: (v) => (v === 'cloud' ? 'In OPERA Cloud' : linkLabel[v as Link]?.replace('Go to ', '') ?? v),
    sort: byOrder(linkOrder),
  },
  {
    key: 'month',
    label: 'Arrival month',
    text: (v) => (/^\d{4}-\d{2}$/.test(v) ? monthLabel(v) : v || '—'),
    sort: (a, b) => a.localeCompare(b),
  },
  {
    key: 'roomType',
    label: 'Room type',
    text: (v) => v,
    sort: (a, b) => a.localeCompare(b),
  },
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
  // The setting extractIdColumn: '' = detect the column on each comparison.
  const [keyCol, setKeyCol] = useState('')
  useEffect(() => {
    App.ExtractIDColumn().then(setKeyCol).catch(() => undefined)
  }, [])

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
  // The extract is shared with Availability balance (it can be changed there too, 20p):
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

  const chooseKey = async (col: string) => {
    try {
      await App.SetExtractIDColumn(col)
      setKeyCol(col)
      if (extract) compare()
    } catch (e) {
      setErr(errorText(e))
    }
  }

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
  // The banner's tone, as on Availability balance.
  const bannerTone: Tone = situation === 'failed' ? 'bad' : situation !== 'done' || !s ? 'idle' : s.needAttention ? 'bad' : s.notReadBack ? 'warn' : 'ok'
  const compareBtn = (label = 'Compare again') => (
    <button type="button" className="n-btn" onClick={compare} title="Compare the extract with the job store and the saved read-back. No cloud call.">
      {label}
    </button>
  )

  const sinceTotal = t?.since ? t.since.new.length + t.since.changed.length + t.since.cancelled.length : 0
  const [extractAt] = useFileTimes([extract], t)

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <div>
        <h1>
          Future reservations
          <Hint text="Every future reservation from the V5 extract, followed until it is in OPERA Cloud with the same dates, room type, block and status. The extract is the hotel's one extract: Availability balance and Verify read the same file. The monitor never posts: each reservation links to the migration step that fixes it." />
        </h1>
        {/* This comparison, under the title (user, 2026-11-12). */}
        <AboutLine
          items={[
            extract && extractAt && 'V5 extract ' + savedAt(extractAt),
            t && 'Arrivals ' + stay({ arrival: t.firstArrival, departure: t.lastArrival }),
            t && t.resorts.length > 0 && 'Resort ' + t.resorts.join(', '),
            t && <span title={t.out}>Files in {t.out}</span>,
          ]}
        />
      </div>

      {/* The banner, as on Availability balance (user, 2026-11-12): the outcome, the read, the
          figures as cards and the extract. */}
      <section className={'av-card av-banner ' + bannerTone} aria-labelledby="tr-banner-h" aria-live="polite">
        <div className="av-banner-top">
          <h2 id="tr-banner-h">Reservations Comparison</h2>
          {situation === 'done' && s && (
            <div className="av-refresh">
              <button
                type="button"
                className="n-btn av-refresh-btn"
                onClick={refresh}
                title="Read every reservation arriving in the extract's dates from OPERA Cloud (GETs only), save it, then compare. Nothing is sent."
              >
                Refresh from OPERA Cloud
              </button>
              <span title={lastRead ? age(lastRead.readAt) : undefined}>{lastRead ? 'Read ' + readTime(lastRead.readAt) : 'OPERA Cloud not read yet'}</span>
            </div>
          )}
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
            <span>The comparison was stopped.</span>
            {compareBtn('Compare')}
          </div>
        )}
        {extract && situation === 'failed' && (
          <div className="n-row">
            <span>{err}</span>
            {compareBtn()}
          </div>
        )}
        {extract && situation === 'waiting' && <div className="n-row">{compareBtn('Compare')}</div>}

        {extract && situation === 'done' && s && (
          <>
            <Metrics s={s} />
            <TemplateRow rows={allRows} />
            {s.needAttention > 0 && (
              <p style={{ color: 'var(--n-text-2)', fontSize: 14 }}>
                {attentionSentence(s)} Each one changes the room type balance, so it also shows on{' '}
                <a href="#" style={{ fontWeight: 600 }} onClick={(e) => (e.preventDefault(), props.onAvailability())}>
                  Availability balance
                </a>
                .
              </p>
            )}
          </>
        )}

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
        {extract && (
          <div className="n-row">
            <span className="n-dim">Match by</span>
            <select
              value={keyCol}
              disabled={!!busy}
              onChange={(e) => chooseKey(e.target.value)}
              aria-label="Extract column of the posted reservation IDs"
              title="The extract column that holds the reservation ID the tool posted with (the PMSID in OPERA Cloud). The PMSID is the V5 confirmation number, so Auto uses CONFIRMATION_NO and warns when the posted reservations are found under RESV_NAME_ID instead. Saved for this hotel; Availability balance and the deposit and guest ledgers use it too."
            >
              <option value="">Auto (CONFIRMATION_NO)</option>
              <option value="RESV_NAME_ID">RESV_NAME_ID</option>
              <option value="CONFIRMATION_NO">CONFIRMATION_NO</option>
            </select>
            {t?.key && situation === 'done' && <span className="n-dim">{keyLine(t.key)}</span>}
          </div>
        )}
        {extract && situation === 'done' && t?.key?.warning && <div className="n-msg err">{t.key.warning}</div>}
        {!extract && err && <div className="n-msg err">{err}</div>}
      </section>

      {extract && (
        <section className="n-card n-amber" aria-labelledby="tr-since">
          <div className="n-cardhead">
            <div style={{ flex: '1 1 360px', minWidth: 0 }}>
              <h2 id="tr-since">
                V5 is still taking bookings
                <Hint text="The monitor only reports them. They reach OPERA Cloud through a new OXI export from V5: put it in the migration folder, then Check and Post (changed reservations with Update changed records on, cancellations with Cancel reservations on). Both files are remembered for this hotel." />
              </h2>
              <p style={{ marginTop: 4, color: 'var(--n-text-2)', fontSize: 14 }}>
                {since ? (
                  <>
                    Older extract{' '}
                    <span className="mono" title={since}>
                      {base(since)}
                    </span>
                    {t?.since ? '. Since then V5 has:' : '.'}
                  </>
                ) : (
                  'Choose an older extract to see what V5 added, changed and cancelled since it was taken.'
                )}
              </p>
            </div>
            {since && t?.since && (
              <div className="n-bignums">
                <div className="n-bignum">
                  <b>{n(t.since.new.length)}</b>
                  <span>new</span>
                </div>
                <div className="n-bignum">
                  <b>{n(t.since.changed.length)}</b>
                  <span>changed</span>
                </div>
                <div className="n-bignum">
                  <b>{n(t.since.cancelled.length)}</b>
                  <span>cancelled</span>
                </div>
              </div>
            )}
            <div className="n-row">
              <button type="button" className="n-btn" disabled={!!busy} onClick={() => pick(since, setSince, 'Older V5 future reservations extract')}>
                {since ? 'Change older extract' : 'Choose older extract…'}
              </button>
              {since && (
                <button type="button" className="n-btn" disabled={!!busy} onClick={() => setSince('')}>
                  Clear
                </button>
              )}
              {since && sinceTotal > 0 && (
                <button type="button" className="n-btn primary" onClick={() => props.onGo('check')} title="The changes reach OPERA Cloud through a new OXI export: Check it, then Post">
                  Go to Step 2 Check
                </button>
              )}
            </div>
          </div>
          {since && t?.since && <SinceList since={t.since} />}
        </section>
      )}

      {situation === 'done' && s && s.needAttention > 0 && (
        <section className="n-card" aria-labelledby="tr-need">
          <h2 id="tr-need">
            Need attention
            <Hint text="Pick a reservation to compare V5 with OPERA Cloud field by field and see the next step." />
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
              <input type="search" value={f.text} title="Rows whose V5 or OPERA Cloud confirmation number contains this text" onChange={(e) => setFilter('text', e.target.value)} />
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
                          <td className="mono n-dim">{r.ocConfirmation || r.ocId || '—'}</td>
                          <td style={{ whiteSpace: 'nowrap' }}>{stay(r)}</td>
                          <td className="mono">{r.roomType || '—'}</td>
                          <td>
                            <span className={'n-kind ' + kindTone[r.kind]}>{kinds[r.kind]}</span> {r.byHand && <ByHand />}{' '}
                            <span style={{ fontSize: 13, color: 'var(--n-text-2)' }}>{r.issue}</span>
                          </td>
                          <td className="n-nextstep">{r.link === 'cloud' ? 'In OPERA Cloud' : linkLabel[r.link].replace('Go to ', '')}</td>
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

      {t && lines.length > 0 && (
        <Disclose label="Log">
          <pre className="mono n-dim" style={{ whiteSpace: 'pre-wrap', margin: 0 }}>
            {lines.join('\n')}
          </pre>
        </Disclose>
      )}
    </div>
  )
}

// attentionSentence is the mock-up's line under the stages: "28 need attention: 13 not posted,
// 11 with a discrepancy, 2 shares not joined." Kinds with none are left out.
// keyLine says which column linked the reservations and how many posted ones each holds.
function keyLine(k: NonNullable<TrackOut['key']>): string {
  const how = k.setting === 'auto' ? 'Auto' : 'set for this hotel'
  if (!k.posted) return k.column + ' (' + how + '; no posted reservations yet)'
  const found = k.column === 'CONFIRMATION_NO' ? k.byConfirmation : k.byResvNameId
  return `${k.column} (${how}): ${found.toLocaleString()} of ${k.posted.toLocaleString()} posted reservations found; RESV_NAME_ID ${k.byResvNameId.toLocaleString()}, CONFIRMATION_NO ${k.byConfirmation.toLocaleString()}`
}

function attentionSentence(s: TrackOut['summary']): string {
  const b = s.byKind ?? ({} as Record<Kind, number>)
  const parts: [number, string][] = [
    [b.missing, 'not posted'],
    [b.differs, 'with a discrepancy'],
    [b.share, b.share === 1 ? 'share not joined' : 'shares not joined'],
    [b.extra, 'only in OPERA Cloud'],
    [b.cancelled, 'cancelled in V5 but still active in OPERA Cloud'],
  ]
  const list = parts.filter(([v]) => v > 0).map(([v, t]) => n(v) + ' ' + t)
  return n(s.needAttention) + ' need attention' + (list.length ? ': ' + list.join(', ') : '') + '.'
}

// Metrics are the banner's figures, one card each, as on Availability balance (they replace the
// bars of Where every reservation is, user 2026-11-12).
function Metrics(props: { s: TrackOut['summary'] }) {
  const s = props.s
  const b = s.byKind ?? ({} as Record<Kind, number>)
  const pill = (tone: 'ok' | 'warn' | 'bad', text: string) => <span className={'av-pill ' + tone}>{text}</span>
  return (
    <div className="av-metrics">
      <div className="av-metric" title="Its reservations that are not cancelled">
        <span className="av-metric-k">In the V5 extract</span>
        <span className="av-metric-v">{n(s.inExtract)}</span>
        {s.cancelledInV5 > 0 && <span className="n-dim">{n(s.cancelledInV5)} cancelled in V5</span>}
      </div>
      <div className="av-metric" title="Created in OPERA Cloud by the tool">
        <span className="av-metric-k">Posted to OPERA Cloud</span>
        <span className="av-metric-v">
          {n(s.posted)} of {n(s.inExtract)}
        </span>
        {b.missing ? pill('bad', n(b.missing) + ' not posted') : pill('ok', 'All posted')}
        {(s.byHand ?? 0) > 0 && <span className="n-dim">{n(s.byHand ?? 0)} of them made by hand in OPERA Cloud</span>}
      </div>
      <div className="av-metric" title="Found in OPERA Cloud with the same arrival, departure, room type, rate code, block and status">
        <span className="av-metric-k">Read back, no discrepancy</span>
        <span className="av-metric-v">
          {n(s.readBackOk)} of {n(s.inExtract)}
        </span>
        {s.notReadBack ? pill('warn', n(s.notReadBack) + ' not read back yet') : pill('ok', 'All read back')}
      </div>
      <div className="av-metric" title="Not posted, different, share not joined, only in OPERA Cloud, or cancelled in V5 but still active in OPERA Cloud">
        <span className="av-metric-k">Need attention</span>
        <span className="av-metric-v">{n(s.needAttention)}</span>
        {s.needAttention ? pill('bad', 'Should be 0') : pill('ok', 'None')}
      </div>
    </div>
  )
}

// ByHand marks a reservation made by hand in OPERA Cloud and told to the job store (phase 23d).
function ByHand() {
  return (
    <span className="n-pill idle" title="Made by hand in OPERA Cloud and told to the job store with Manual resolved (Step 5 Post)">
      by hand
    </span>
  )
}

// TemplateRow saves the CSV templates of Manual resolved (phase 23d): reservations with the V5
// confirmation numbers of the reservations not posted, blocks with the job store's blocks not
// created; the OPERA Cloud column is left to fill. Nothing is read from OPERA Cloud.
function TemplateRow(props: { rows: Row[] }) {
  const [msg, setMsg] = useState('')
  const notPosted = props.rows.filter((r) => r.kind === 'missing' && r.v5Confirmation).map((r) => r.v5Confirmation ?? '')
  const save = async (kind: 'reservation' | 'block', values: string[]) => {
    setMsg('')
    try {
      const path = await App.SaveFile('Save the CSV template', kind === 'block' ? 'resolve-blocks.csv' : 'resolve-reservations.csv')
      if (!path) return
      const lines = await App.ResolveTemplate(kind, path, values)
      setMsg('Saved ' + base(path) + ' with ' + n(lines) + (lines === 1 ? ' line' : ' lines') + ' to fill: put the OPERA Cloud value beside each V5 value, then Manual resolved on Step 5 Post.')
    } catch (e) {
      setMsg(errorText(e))
    }
  }
  return (
    <div className="n-row" style={{ alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
      <span className="n-dim">
        Made by hand in OPERA Cloud?
        <Hint text="When a reservation or block could not be posted and was made by hand in OPERA Cloud, save a template, fill in the OPERA Cloud confirmation number or block code, and use Manual resolved on Step 5 Post: the job store then knows it and its waiting steps go on." />
      </span>
      <button type="button" className="n-btn" onClick={() => save('reservation', notPosted)} disabled={notPosted.length === 0} title="The V5 confirmation numbers of the reservations not posted">
        CSV template: reservations ({n(notPosted.length)})
      </button>
      <button type="button" className="n-btn" onClick={() => save('block', [])} title="The blocks of the job store that are not created in OPERA Cloud">
        CSV template: blocks
      </button>
      {msg && <span className="n-dim">{msg}</span>}
    </div>
  )
}

function SinceList(props: { since: NonNullable<TrackOut['since']> }) {
  const all = [
    ...props.since.new.map((c) => ({ c, what: 'new' })),
    ...props.since.changed.map((c) => ({
      c,
      what: 'changed: ' + (c.fields ?? []).join(', '),
    })),
    ...props.since.cancelled.map((c) => ({
      c,
      what: c.fields?.length ? c.fields.join(', ') : 'cancelled',
    })),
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
    <div
      style={{
        display: 'flex',
        flexDirection: 'column',
        gap: 10,
        padding: '4px 0 8px',
      }}
    >
      <div className="n-cardhead">
        <strong>
          Compare {r.v5Confirmation || r.v5Id || r.ocConfirmation || r.ocId} · {stay(r)}
        </strong>
        <span className={'n-kind ' + kindTone[r.kind]}>{kinds[r.kind]}</span>
        {r.byHand && <ByHand />}
      </div>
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
