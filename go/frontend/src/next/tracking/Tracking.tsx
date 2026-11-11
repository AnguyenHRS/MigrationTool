// Reservation tracking (phase 20f), as in the mock-up: every reservation of the V5 future
// reservations extract followed into OPERA Cloud. `monitor reservations` compares the extract
// with the job store and the saved read-back, offline; "Read back again" adds --refresh, which
// reads OPERA Cloud by arrival range with GETs only. The monitor never posts: where the mock-up
// had action buttons, each reservation says what to do and links to the migration step that
// does it (changes reach OPERA Cloud through a new OXI export).
import { useEffect, useRef, useState } from 'react'
import { App, errorText, EventsOn, failure, output, Result } from '../../api'
import { Hint, Part, Pill, Split, type Tone } from '../parts'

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
// In a sentence: "11 not posted, 2 cancelled in V5" (V5 and OPERA Cloud keep their capitals).
const kindText: Record<Kind, string> = {
  missing: 'not posted',
  differs: 'posted with a discrepancy',
  share: 'shares not joined',
  extra: 'only in OPERA Cloud',
  cancelled: 'cancelled in V5',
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
const n = (x: number) => x.toLocaleString('en-US')
const base = (p: string) => p.split(/[\\/]/).pop() ?? p

export default function Tracking(props: { active: boolean; round: number; onGo: (link: Link) => void; onAvailability: () => void }) {
  const [extract, setExtract] = useState('')
  const [since, setSince] = useState('')
  const [loaded, setLoaded] = useState(false)
  const [t, setT] = useState<TrackOut>()
  const [filter, setFilter] = useState<'all' | Kind>('all')
  const [sel, setSel] = useState(0)
  const [busy, setBusy] = useState('')
  const [err, setErr] = useState('')
  const [lines, setLines] = useState<string[]>([])
  const listening = useRef(false)
  const ran = useRef(false)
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

  const run = async (label: string, f: () => Promise<Result>) => {
    setBusy(label)
    setErr('')
    setLines([])
    listening.current = true
    try {
      const r = await f()
      const stop = failure(r)
      if (stop) setErr(stop)
      else {
        setT(output<TrackOut>(r))
        setSel(0)
      }
    } catch (e) {
      setErr(errorText(e))
    }
    listening.current = false
    setBusy('')
  }
  const compare = () => run('Comparing', () => App.Tracking(extract, since))
  const refresh = () => run('Reading OPERA Cloud', () => App.TrackingRefresh(extract, since))
  // The first visit with a remembered extract compares at once (offline, no cloud call).
  // A new round (a post ended, another folder, phase 20u) compares again when next shown.
  const seenRound = useRef(props.round)
  useEffect(() => {
    if (seenRound.current !== props.round) {
      seenRound.current = props.round
      ran.current = false
    }
    if (props.active && loaded && extract && !ran.current) {
      ran.current = true
      compare()
    }
  }, [props.active, loaded, extract, props.round])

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
  const rows = (t?.rows ?? []).filter((r) => filter === 'all' || r.kind === filter)
  const selected = rows[Math.min(sel, rows.length - 1)]

  // The V5 files, in the side bar (Split).
  const sideBar = (
    <>
      <div className="n-side-file">
        <span className="n-side-label">V5 extract</span>
        <span className={extract ? 'mono' : 'n-dim'} title={extract}>
          {extract ? base(extract) : 'No extract chosen'}
        </span>
        <div className="n-row">
          <button type="button" className="n-btn" disabled={!!busy} onClick={() => pick(extract, setExtract, 'V5 future reservations extract')}>
            Choose…
          </button>
        </div>
      </div>
      <div className="n-side-file">
        <span className="n-side-label">Older extract</span>
        <span className={since ? 'mono' : 'n-dim'} title={since}>
          {since ? base(since) : 'None (optional)'}
        </span>
        <div className="n-row">
          <button type="button" className="n-btn" disabled={!!busy} onClick={() => pick(since, setSince, 'Older V5 future reservations extract')}>
            Choose…
          </button>
          {since && (
            <button type="button" className="n-btn" disabled={!!busy} onClick={() => setSince('')}>
              Clear
            </button>
          )}
        </div>
      </div>
      <button type="button" className="n-btn primary" disabled={!extract || !!busy} onClick={compare} title="Compare the extract with the job store and the saved read-back. No cloud call.">
        {busy || 'Compare'}
      </button>
      {t && (
        <div className="n-dim n-side-meta">
          <span>Arrivals {stay({ arrival: t.firstArrival, departure: t.lastArrival })}</span>
          {t.resorts.length > 0 && <span>Resort {t.resorts.join(', ')}</span>}
          <span title={t.out}>Files in {base(t.out)}</span>
        </div>
      )}
      {err && <div className="n-msg err">{err}</div>}
      {busy && lines.length > 0 && <div className="n-dim mono">{lines[lines.length - 1]}</div>}
    </>
  )

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <div className="n-row" style={{ justifyContent: 'space-between', alignItems: 'flex-start' }}>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 6, maxWidth: 720 }}>
          <h1>Reservation tracking<Hint text="Every future reservation from the V5 extract, followed until it is in OPERA Cloud with the same dates, room type, block and status." /></h1>
        </div>
        <div className="n-row">
          <span className="n-dim">{lastRead ? 'OPERA Cloud read ' + readTime(lastRead.readAt) : 'OPERA Cloud not read yet'}</span>
          <button type="button" className="n-btn" disabled={!extract || !!busy} onClick={refresh} title="Read every reservation arriving in the extract's dates from OPERA Cloud (GETs only), save it, then compare. Nothing is sent.">
            Read back again
          </button>
        </div>
      </div>

      <Split id="tracking" title="V5 files" hint="The V5 future reservations extract (.xlsx or .csv; the guest columns are not read) is required. An older extract shows what V5 added, changed and cancelled since then. The files are remembered for this hotel." side={sideBar}>
        {!t && !busy && (
          <section className="n-card">
            <p className="n-dim">Choose the V5 future reservations extract in V5 files, then Compare.</p>
          </section>
        )}
        {t && s && (
          <>
            <Part
              id="tr-where"
              title="Where every reservation is"
              hint="In the V5 extract: its reservations that are not cancelled. Posted: created in OPERA Cloud by the tool. Read back, no discrepancy: found in OPERA Cloud with the same arrival, departure, room type, rate code, block and status. Need attention: not posted, different, share not joined, only in OPERA Cloud, or cancelled in V5 but still active in OPERA Cloud. Each one changes the room type balance, so it also shows on Availability balance."
              summary={<Pill tone={s.needAttention ? 'bad' : 'ok'}>{s.needAttention ? n(s.needAttention) + ' need attention' : 'Nothing needs attention'}</Pill>}
            >
              <Stages s={s} />
              <p>
                {s.needAttention === 0
                  ? 'Nothing needs attention.'
                  : n(s.needAttention) + ' need attention: ' + kindOrder.filter((k) => s.byKind[k] > 0).map((k) => n(s.byKind[k]) + ' ' + kindText[k]).join(', ') + '. '}
                {s.needAttention > 0 && (
                  <a href="#" onClick={(e) => (e.preventDefault(), props.onAvailability())}>
                    Availability balance
                  </a>
                )}
              </p>
              {s.notReadBack > 0 && (
                <p>
                  {n(s.notReadBack)} posted reservation{s.notReadBack === 1 ? '' : 's'} not read back yet
                  <Hint text="Their arrival dates were not in a Refresh. Read back again to check them." />
                </p>
              )}
              {s.cancelledInV5 > 0 && <p>{n(s.cancelledInV5)} cancelled in V5</p>}
            </Part>

            <Part
              id="tr-since"
              title="V5 is still taking bookings"
              hint="Choose an older extract to see what V5 added, changed and cancelled since then. The monitor only reports them. They reach OPERA Cloud through a new OXI export from V5: put it in the migration folder, then Check and Post (changed reservations with Update changed records on, cancellations with Cancellation sync on)."
              summary={t.since ? n(t.since.new.length) + ' new · ' + n(t.since.changed.length) + ' changed · ' + n(t.since.cancelled.length) + ' cancelled' : 'No older extract'}
            >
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
                <p className="n-dim">No older extract chosen.</p>
              )}
            </Part>

            <Part id="tr-months" title="By arrival month" hint="Red = needs attention. Arrivals soonest first matter most." summary={n(t.months.length) + ' months'}>
              <Months months={t.months} />
            </Part>

            <Part
              id="tr-attention"
              title="Need attention"
              hint="Pick a reservation to compare V5 with OPERA Cloud field by field and see the next step."
              summary={n(s.needAttention)}
            >
              <div className="n-row" role="group" aria-label="Filter">
                {(['all', ...kindOrder] as const).map((k) => (
                  <button
                    key={k}
                    type="button"
                    className={'n-chip' + (filter === k ? ' on' : '')}
                    aria-pressed={filter === k}
                    onClick={() => {
                      setFilter(k)
                      setSel(0)
                    }}
                  >
                    {k === 'all' ? 'All ' + n(s.needAttention) : kinds[k] + ' ' + n(s.byKind[k] ?? 0)}
                  </button>
                ))}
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
                      {rows.map((r, i) => (
                        <tr key={r.kind + (r.v5Id ?? '') + (r.ocId ?? '')} className={r === selected ? 'sel' : ''} onClick={() => setSel(i)}>
                          <td className="mono">
                            <button type="button" className="n-linkbtn" onClick={() => setSel(i)} aria-label={'Compare ' + (r.v5Confirmation || r.v5Id || r.ocConfirmation)}>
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
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </Part>

            {selected && <Compare r={selected} onGo={props.onGo} onAvailability={props.onAvailability} />}
          </>
        )}
      </Split>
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

function Compare(props: { r: Row; onGo: (l: Link) => void; onAvailability: () => void }) {
  const r = props.r
  const tone: Tone = r.kind === 'extra' ? 'idle' : r.kind === 'differs' || r.kind === 'share' ? 'warn' : 'bad'
  return (
    <Part
      id="tr-compare"
      title={'Compare ' + (r.v5Confirmation || r.v5Id || r.ocConfirmation || r.ocId) + ' · ' + stay(r)}
      summary={<span className={'n-kind ' + kindTone[r.kind]}>{kinds[r.kind]}</span>}
    >
      <div className="n-tablebox">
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
      </div>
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
    </Part>
  )
}
