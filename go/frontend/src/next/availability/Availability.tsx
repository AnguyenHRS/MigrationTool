// Availability balance (phases 20g1, 20g2, 20p): the V5 availability report next to OPERA Cloud's
// AvailableRooms per cloud room type and night. `monitor availability` compares offline with the
// saved read-back; "Refresh from OPERA Cloud" adds --refresh, which reads the business date and
// the availability with GETs only. AvailableRooms includes overbooking, so a different
// overbooking setup shows as a difference. With the V5 future reservations extract (20g2) every
// room night of difference is put under one cause (hotel level first, then each reservation
// under its first problem, the rest "Not explained", decisions.md 2026-11-07); the Room Type and
// Room Status reports and the V5 block files add the hotel-level causes and the V5 check (does
// the extract explain the V5 report). The monitor never posts.
// 20p (user, 2026-11-12): laid out as the Availability balance artboard of the user's mock-up
// canvas: the banner with the outcome, the age of the read, Refresh from OPERA Cloud and What is
// compared (the V5 files and the formula); Monitoring period; the grid of squares (Big number V5
// or OPERA Cloud, only nights with a discrepancy); the selected square's detail; Why it does not
// balance; then the reservations, By room type, the V5 check and the blocks. Compare runs by
// itself once per set of files and round, with Stop. The extract is the hotel's one extract,
// shared with Reservation tracking and Verify (20o).
import { useEffect, useMemo, useRef, useState } from 'react'
import { App, errorText, EventsOn, failure, output, Result } from '../../api'
import { Hint, Part, Pill, useStored } from '../parts'
import { AvailOut, Balance, BlockRow, CellBalance, causeLabel, causeNext, extractGap, n, outcome, reservationsFor, signed, whyRows, type Outcome, type WhyRow } from './balanceModel'

interface Files {
  report: string
  extract: string
  roomTypes: string
  roomStatus: string
  blocks: string
}
type Input = keyof Files

const monthNames = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
function day(d: string): string {
  const [y, m, dd] = d.split('-')
  if (!y || !m || !dd) return d || '—'
  return dd + ' ' + monthNames[Number(m) - 1] + ' ' + y
}
// short is "1 Sep" (no year).
function short(d: string): string {
  const [, m, dd] = d.split('-')
  return Number(dd) + ' ' + monthNames[Number(m) - 1]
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
const base = (p: string) => p.split(/[\\/]/).pop() ?? p
const shown = 300

type Situation = 'comparing' | 'stopped' | 'failed' | 'done' | 'waiting'
type Pick = { roomType: string; night: string }

// Section is a card of the mock-up's layout that collapses to its title line (▾/▸) and expands
// again (user, 2026-11-12: every part can be expanded and collapsed). Open or closed is kept per
// section on this computer, as for Part. The actions show only while it is open.
function Section(props: { id: string; title: React.ReactNode; hint?: string; summary?: React.ReactNode; actions?: React.ReactNode; flush?: boolean; children: React.ReactNode }) {
  const [open, setOpen] = useStored('n-part:' + props.id, true)
  const h = 'av-h-' + props.id
  return (
    <section className={'av-card' + (props.flush ? ' av-flush' : '')} aria-labelledby={h}>
      <div className={'av-sec-head' + (props.flush ? ' pad' : '') + (open ? '' : ' closed')}>
        <button type="button" className="av-sec-toggle" aria-expanded={open} onClick={() => setOpen(!open)} title={open ? 'Collapse to one line' : 'Expand'}>
          <span className="av-caret" aria-hidden="true">
            {open ? '▾' : '▸'}
          </span>
          <h2 id={h}>{props.title}</h2>
        </button>
        {props.hint && <Hint text={props.hint} />}
        {props.summary && <span className="av-sec-sum">{props.summary}</span>}
        {open && props.actions && <div className="av-sec-actions">{props.actions}</div>}
      </div>
      {open && props.children}
    </section>
  )
}

export default function Availability(props: { active: boolean; round: number; onMap: () => void; onTracking: () => void; onPost: () => void }) {
  const [files, setFiles] = useState<Files>({ report: '', extract: '', roomTypes: '', roomStatus: '', blocks: '' })
  const [loaded, setLoaded] = useState(false)
  const [a, setA] = useState<AvailOut>()
  const [cell, setCell] = useState<Pick>()
  const [cause, setCause] = useState('all')
  const [busy, setBusy] = useState('')
  const [err, setErr] = useState('')
  const [stopped, setStopped] = useState(false)
  const [lines, setLines] = useState<string[]>([])
  const [resvOpen, setResvOpen] = useState(false)
  const [scrollTo, setScrollTo] = useState(0)
  const listening = useRef(false)
  const stopRef = useRef(false)
  const resvRef = useRef<HTMLDivElement>(null)
  useEffect(() => EventsOn('log', (l: string) => listening.current && setLines((ls) => [...ls, l])), [])

  useEffect(() => {
    App.AvailabilityInputs()
      .then((f) => f && setFiles({ report: f.report ?? '', extract: f.extract ?? '', roomTypes: f.roomTypes ?? '', roomStatus: f.roomStatus ?? '', blocks: f.blocks ?? '' }))
      .catch(() => undefined)
      .finally(() => setLoaded(true))
  }, [])
  useEffect(() => {
    if (!loaded) return
    App.SetAvailabilityInputs(files).catch(() => undefined)
  }, [files, loaded])
  // The extract is the hotel's one extract (phase 20o), also chosen in Reservation tracking:
  // read it again each time the tab opens, before the compare below, so both screens use it.
  const [synced, setSynced] = useState(false)
  useEffect(() => {
    if (!props.active || !loaded) {
      setSynced(false)
      return
    }
    App.AvailabilityInputs()
      .then((f) => f && setFiles((cur) => (cur.extract === (f.extract ?? '') ? cur : { ...cur, extract: f.extract ?? '' })))
      .catch(() => undefined)
      .finally(() => setSynced(true))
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
        setA(output<AvailOut>(r))
        setCell(undefined)
      }
    } catch (e) {
      if (stopRef.current) setStopped(true)
      else setErr(errorText(e))
    }
    listening.current = false
    setBusy('')
  }
  const compare = () => run('Comparing', () => App.Availability(files))
  const refresh = () => run('Reading OPERA Cloud', () => App.AvailabilityRefresh(files))
  const stop = () => {
    stopRef.current = true
    App.Cancel()
  }
  // Compare (offline, no cloud call) runs by itself once for the same files and round: when the
  // tab opens with a report, when a file is chosen, changed or cleared (here or the extract in
  // Reservation tracking), and again after a new round (a post ended, another folder, 20u). A
  // failure waits for the button.
  const ranFor = useRef('')
  useEffect(() => {
    const key = [files.report, files.extract, files.roomTypes, files.roomStatus, files.blocks, props.round].join('|')
    if (props.active && synced && !busy && files.report && ranFor.current !== key) {
      ranFor.current = key
      compare()
    }
  }, [props.active, synced, busy, files, props.round])

  const pick = async (key: Input) => {
    try {
      const p = await App.OpenAvailabilityInput(key, files[key] || files.report)
      if (p) setFiles((f) => ({ ...f, [key]: p }))
    } catch (e) {
      setErr(errorText(e))
    }
  }
  const clear = (key: Input) => setFiles((f) => ({ ...f, [key]: '' }))

  const cellBalance = useMemo(() => {
    const m = new Map<string, CellBalance>()
    for (const c of a?.balance?.cells ?? []) m.set(c.roomType + '|' + c.night, c)
    return m
  }, [a])
  // The square shown in the detail: the one clicked, else the first with a discrepancy.
  const firstDiff = useMemo<Pick | undefined>(() => {
    for (const x of a?.nights ?? []) for (const c of x.cells) if (c.diff) return { roomType: c.roomType, night: x.night }
    return undefined
  }, [a])

  // A cause in Why it does not balance opens the reservations part, filtered, and scrolls to it.
  const showReservations = (c: string) => {
    setCause(c)
    setResvOpen(true)
    setScrollTo((x) => x + 1)
  }
  useEffect(() => {
    if (scrollTo) resvRef.current?.scrollIntoView({ behavior: 'smooth', block: 'start' })
  }, [scrollTo])

  const s = a?.summary
  const bal = a?.balance
  const lastRead = a?.readback.length ? a.readback[a.readback.length - 1] : undefined
  const situation: Situation = busy ? 'comparing' : stopped ? 'stopped' : err ? 'failed' : a ? 'done' : 'waiting'
  const out = a ? outcome(a) : undefined
  const why = a ? whyRows(a) : []
  const shownCell = cell ?? firstDiff
  const resvs = reservationsFor(bal, cause)
  const needExtract = !files.extract && !!(files.roomTypes || files.roomStatus || files.blocks)
  const diffNights = (a?.nights ?? []).filter((x) => x.cells.some((c) => c.diff)).length
  const onWhy = (r: WhyRow) => {
    if (r.action === 'map') props.onMap()
    else if (r.action === 'extract') pick('extract')
    else if (r.action === 'filter') showReservations(r.key)
  }
  const tone = situation === 'done' && out ? out.tone : situation === 'failed' ? 'bad' : 'idle'

  return (
    <div className="av" style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <div>
        <h1>Availability balance</h1>
        <p className="av-lead">The migration is complete only when every future reservation is in OPERA Cloud and the availability of every room type matches V5 on every night, with no discrepancy.</p>
      </div>

      {/* The banner: the outcome, the read and What is compared (user, 2026-11-12). */}
      <section className={'av-card av-banner ' + tone} aria-labelledby="av-banner-h" aria-live="polite">
        <div className="av-banner-top">
          <h2 id="av-banner-h">{bannerTitle(situation, out, !!files.report)}</h2>
          {situation === 'done' && (
            <span className="av-read">
              <span title={lastRead ? readTime(lastRead.readAt) : undefined}>{lastRead ? 'OPERA Cloud read ' + age(lastRead.readAt) : 'OPERA Cloud not read yet'}</span>
              {' · '}
              <button type="button" className="av-link" onClick={refresh} title="Read the business date and the availability of every room type for the report's nights from OPERA Cloud (GETs only), save it, then compare. Nothing is sent.">
                Refresh from OPERA Cloud
              </button>
            </span>
          )}
        </div>

        {situation === 'comparing' && (
          <div className="n-row">
            <Pill tone="idle">{busy}…</Pill>
            <span className="n-dim mono">{lines[lines.length - 1] ?? (busy === 'Comparing' ? 'Reading the V5 files' : 'Reading OPERA Cloud (GETs only)')}</span>
            <button type="button" className="n-btn" onClick={stop} title="Stops the comparison; nothing is sent">
              Stop
            </button>
          </div>
        )}
        {situation === 'stopped' && (
          <div className="n-row">
            <span>The comparison was stopped.</span>
            <button type="button" className="n-btn" disabled={!files.report} onClick={compare}>
              Compare
            </button>
          </div>
        )}
        {situation === 'failed' && (
          <div className="n-row">
            <span>{err}</span>
            <button type="button" className="n-btn" disabled={!files.report} onClick={compare} title="Compare with the saved OPERA Cloud availability and reservations. No cloud call.">
              Compare again
            </button>
          </div>
        )}
        {situation === 'waiting' && files.report && (
          <div className="n-row">
            <button type="button" className="n-btn" onClick={compare}>
              Compare
            </button>
          </div>
        )}
        {situation === 'done' && out && <Metrics out={out} diffNights={diffNights} />}

        <Compared a={a} files={files} busy={!!busy} needExtract={needExtract} lines={lines} onPick={pick} onClear={clear} onTracking={props.onTracking} />
      </section>

      {a && s && a.nights.length > 0 && <Balancer a={a} cell={shownCell} picked={!!cell} onCell={setCell} />}

      {a && s && shownCell && <Detail a={a} cell={shownCell} b={cellBalance.get(shownCell.roomType + '|' + shownCell.night)} onPost={props.onPost} onTracking={props.onTracking} />}

      {a && why.length > 0 && <Why rows={why} bal={bal} difference={s?.difference ?? 0} diffNights={diffNights} cause={cause} onRow={onWhy} onTracking={props.onTracking} />}

      {a && bal && (
        <div ref={resvRef}>
          <Part
            id="av-resvs"
            open={resvOpen}
            onToggle={setResvOpen}
            title={'Reservations behind the differences' + (cause !== 'all' ? ': ' + (causeLabel[cause] ?? cause) : '')}
            summary={n(resvs.length)}
            actions={
              <>
                {cause !== 'all' && (
                  <button type="button" className="n-btn" onClick={() => setCause('all')}>
                    Show all
                  </button>
                )}
                <button type="button" className="n-btn" onClick={props.onPost}>
                  Go to Step 5 Post
                </button>
              </>
            }
          >
            {resvs.length === 0 ? (
              <p>No reservation behind the differences.</p>
            ) : (
              <>
                {resvs.length > shown && (
                  <p className="n-dim">
                    The first {n(shown)} of {n(resvs.length)}; balance.csv in {base(a.out)} has them all.
                  </p>
                )}
                <div className="n-tablebox" style={{ maxHeight: 360 }}>
                  <table className="n-table">
                    <thead>
                      <tr>
                        <th>Cause</th>
                        <th>V5 conf.</th>
                        <th>OPERA Cloud conf.</th>
                        <th>Stay</th>
                        <th>Room type</th>
                        <th>Room nights</th>
                        <th>Next step</th>
                      </tr>
                    </thead>
                    <tbody>
                      {resvs.slice(0, shown).map((r) => (
                        <tr key={r.cause + (r.v5Id ?? '') + (r.ocId ?? '')}>
                          <td>{causeLabel[r.cause] ?? r.cause}</td>
                          <td className="mono">{r.v5Confirmation || r.v5Id || '—'}</td>
                          <td className="mono">{r.ocConfirmation || r.ocId || '—'}</td>
                          <td style={{ whiteSpace: 'nowrap' }}>
                            {day(r.arrival)} – {day(r.departure)}
                          </td>
                          <td className="mono">{r.roomType || '—'}</td>
                          <td className="mono">{signed(r.net)}</td>
                          <td>{causeNext[r.cause]}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </>
            )}
          </Part>
        </div>
      )}

      {a && a.roomTypes.length > 0 && (
        <Part id="av-roomtypes" title="By room type" summary={n(a.roomTypes.length) + ' room types'}>
          <div className="n-tablebox">
            <table className="n-table">
              <thead>
                <tr>
                  <th>OPERA Cloud room type</th>
                  <th>V5 room types</th>
                  <th>Nights that differ</th>
                  <th>Net difference</th>
                  <th>Room nights of difference</th>
                </tr>
              </thead>
              <tbody>
                {a.roomTypes.map((r) => (
                  <tr key={r.code}>
                    <td className="mono">{r.code}</td>
                    <td className="mono">{r.onlyInCloud ? 'none (only in OPERA Cloud)' : r.v5Types.join(' + ')}</td>
                    <td className="mono">{n(r.nightsDiffer)}</td>
                    <td className="mono">{signed(r.net)}</td>
                    <td className="mono">{n(r.difference)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {a.unmapped.length > 0 && (
            <>
              <h3>V5 room types without a cloud room type</h3>
              <div className="n-tablebox">
                <table className="n-table">
                  <thead>
                    <tr>
                      <th>V5 room type</th>
                      <th>V5 room nights</th>
                      <th>Problem</th>
                    </tr>
                  </thead>
                  <tbody>
                    {a.unmapped.map((u) => (
                      <tr key={u.v5Type}>
                        <td className="mono">{u.v5Type}</td>
                        <td className="mono">{n(u.roomNights)}</td>
                        <td>{u.problem}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </>
          )}
        </Part>
      )}

      {bal?.v5Check && <V5CheckCard c={bal.v5Check} known={bal.known} v5Date={bal.v5BusinessDate} />}

      {bal?.blocks && bal.blocks.length > 0 && <Blocks blocks={bal.blocks} />}

      {a && !bal && a.differences.length > 0 && (
        <Part id="av-diffs" title="Differences" summary={n(a.differences.length)}>
          {a.differences.length > shown && (
            <p className="n-dim">
              The first {n(shown)} of {n(a.differences.length)}; availability.csv in {base(a.out)} has them all.
            </p>
          )}
          <div className="n-tablebox" style={{ maxHeight: 360 }}>
            <table className="n-table">
              <thead>
                <tr>
                  <th>Night</th>
                  <th>Room type</th>
                  <th>V5 room types</th>
                  <th>V5</th>
                  <th>OPERA Cloud</th>
                  <th>Difference</th>
                </tr>
              </thead>
              <tbody>
                {a.differences.slice(0, shown).map((d) => (
                  <tr key={d.night + d.roomType}>
                    <td style={{ whiteSpace: 'nowrap' }}>{day(d.night)}</td>
                    <td className="mono">{d.roomType}</td>
                    <td className="mono">{d.v5Types || '—'}</td>
                    <td className="mono">{n(d.v5)}</td>
                    <td className="mono">{n(d.oc)}</td>
                    <td className="mono">{signed(d.diff)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Part>
      )}
    </div>
  )
}

function bannerTitle(sit: Situation, out: Outcome | undefined, report: boolean): string {
  if (!report) return 'Choose the V5 availability report'
  if (sit === 'comparing') return 'Comparing V5 with OPERA Cloud'
  if (sit === 'stopped') return 'Comparison stopped'
  if (sit === 'failed') return 'Could not compare'
  if (sit !== 'done' || !out) return 'Not compared yet'
  if (out.tone === 'ok') return 'OPERA Cloud matches V5'
  if (out.tone === 'warn') return 'Not all nights read from OPERA Cloud'
  if (out.tone === 'idle') return out.pill
  return 'OPERA Cloud does not match V5 yet'
}

// Metrics are the banner's figures, one card each (the mock-up's three gate cards).
function Metrics(props: { out: Outcome; diffNights: number }) {
  const o = props.out
  const pill = (tone: 'ok' | 'warn' | 'bad', text: string) => <span className={'av-pill ' + tone}>{text}</span>
  return (
    <div className="av-metrics" title={o.line}>
      <div className="av-metric">
        <span className="av-metric-k">Room type nights that match</span>
        <span className="av-metric-v">
          {n(o.match)} of {n(o.compared)}
        </span>
        {o.compared - o.match ? pill('bad', n(o.compared - o.match) + ' with a discrepancy') : pill('ok', 'Every night matches')}
      </div>
      <div className="av-metric">
        <span className="av-metric-k">Room nights of difference</span>
        <span className="av-metric-v">{n(o.difference)}</span>
        {o.difference ? pill('bad', 'on ' + n(props.diffNights) + ' night' + (props.diffNights === 1 ? '' : 's')) : pill('ok', 'No difference')}
      </div>
      <div className="av-metric">
        <span className="av-metric-k">Cause not defined</span>
        <span className="av-metric-v">{o.notDefined === undefined ? '—' : n(o.notDefined)}</span>
        {o.notDefined === undefined ? pill('warn', 'Needs the future reservations extract') : o.notDefined ? pill('bad', 'Should be 0') : pill('ok', 'Every difference has a cause')}
      </div>
      {o.notRead > 0 && (
        <div className="av-metric">
          <span className="av-metric-k">Not read from OPERA Cloud</span>
          <span className="av-metric-v">{n(o.notRead)}</span>
          {pill('warn', 'Refresh from OPERA Cloud')}
        </div>
      )}
    </div>
  )
}

// Compared is What is compared, moved into the banner (user, 2026-11-12): the V5 report, the
// extract and OPERA Cloud with what each holds, the other V5 reports, and the formula.
function Compared(props: { a?: AvailOut; files: Files; busy: boolean; needExtract: boolean; lines: string[]; onPick: (k: Input) => void; onClear: (k: Input) => void; onTracking: () => void }) {
  const { files } = props
  const [open, setOpen] = useStored('n-part:av-compared', true)
  return (
    <div className="av-compared">
      <button type="button" className="av-sec-toggle" aria-expanded={open} onClick={() => setOpen(!open)} title={open ? 'Collapse to one line' : 'Expand'}>
        <span className="av-caret" aria-hidden="true">
          {open ? '▾' : '▸'}
        </span>
        <h3>What is compared</h3>
        {!open && files.report && <span className="av-sec-sum mono">{base(files.report) + (files.extract ? ' · ' + base(files.extract) : '')}</span>}
      </button>
      {open && <ComparedBody {...props} />}
    </div>
  )
}

function ComparedBody(props: { a?: AvailOut; files: Files; busy: boolean; needExtract: boolean; lines: string[]; onPick: (k: Input) => void; onClear: (k: Input) => void; onTracking: () => void }) {
  const { a, files } = props
  const s = a?.summary
  const lastRead = a?.readback.length ? a.readback[a.readback.length - 1] : undefined
  const file = (k: Input, label: string, choose: string, empty: string) => (
    <div className="av-other">
      <span className="av-other-k">{label}</span>
      <span className={files[k] ? 'mono' : 'n-dim'} title={files[k]}>
        {files[k] ? base(files[k]) : empty}
      </span>
      <span className="n-row">
        <button type="button" className="av-btn" disabled={props.busy || !files.report} onClick={() => props.onPick(k)}>
          {files[k] ? 'Change' : choose}
        </button>
        {files[k] && (
          <button type="button" className="av-btn" disabled={props.busy} onClick={() => props.onClear(k)}>
            Clear
          </button>
        )}
      </span>
    </div>
  )
  return (
    <>
      <div className="av-sources">
        <div className="av-source" style={{ borderTopColor: 'var(--n-muted)' }}>
          <div className="av-source-k">V5 availability report</div>
          <div className="av-file" title={files.report}>
            {files.report ? base(files.report) : 'detail_avail*.txt, saved as delimited data'}
          </div>
          {a && s && (
            <div>
              {day(a.reportFirst)} to {day(a.reportLast)} · {n(s.nights)} nights compared · {n(s.roomTypes)} room types
              {s.pastNights > 0 && ' · ' + n(s.pastNights) + ' past nights left out'}
            </div>
          )}
          <button type="button" className={'av-btn' + (files.report ? '' : ' primary')} disabled={props.busy} onClick={() => props.onPick('report')}>
            {files.report ? 'Load another report' : 'Choose the report…'}
          </button>
        </div>
        <div className="av-source" style={{ borderTopColor: 'var(--n-line-strong)' }}>
          <div className="av-source-k">V5 future reservations extract</div>
          <div className="av-file" title={files.extract}>
            {files.extract ? base(files.extract) : 'Not chosen: the cause of each difference needs it'}
          </div>
          <div>
            The hotel's one extract, also used by{' '}
            <a href="#" onClick={(e) => (e.preventDefault(), props.onTracking())}>
              Reservation tracking
            </a>{' '}
            and Verify
          </div>
          <span className="n-row">
            <button type="button" className="av-btn" disabled={props.busy || !files.report} onClick={() => props.onPick('extract')}>
              {files.extract ? 'Load another extract (.csv or .xlsx)' : 'Choose the extract…'}
            </button>
            {files.extract && (
              <button type="button" className="av-btn" disabled={props.busy} onClick={() => props.onClear('extract')}>
                Clear
              </button>
            )}
          </span>
        </div>
        <div className="av-source" style={{ borderTopColor: 'var(--n-accent)' }}>
          <div className="av-source-k">OPERA Cloud availability</div>
          <div className="av-file-note">Max. Available Rooms, room types through the room type mapping</div>
          <div>Same nights and room types as the V5 report</div>
          {a && (
            <div title={a.dateSource === 'cloud' ? 'From OPERA Cloud at the last read' : "Today, until a read gives OPERA Cloud's"}>
              Business date {day(a.businessDate)}
              {lastRead && ' · read ' + readTime(lastRead.readAt)}
            </div>
          )}
        </div>
      </div>
      <div className="av-others">
        {file('roomTypes', 'Room Type report', 'Choose…', 'Optional: Room_type.txt, the rooms per room type')}
        {file('roomStatus', 'Room Status report', 'Choose…', 'Optional: Room_Status.txt, the out of order rooms')}
        {file('blocks', 'V5 block files', 'Choose a folder…', 'Optional: a folder of OXI block files, the block grids')}
      </div>
      {props.needExtract && <div className="n-msg err">Choose the future reservations extract: the other V5 reports explain the balance with it.</div>}
      <div className="av-formula">
        <strong>Per room type and night:</strong>
        <span className="av-term">Rooms of the type</span> −<span className="av-term">Out of order rooms</span> −<span className="av-term">Rooms taken by reservations (a share counts once)</span> −
        <span className="av-term">Block rooms not picked up</span> =<span className="av-term av-term-res">Available</span>
      </div>
      {a && (
        <details className="av-files">
          <summary>Files of this comparison and the log</summary>
          <div className="n-dim mono" title={a.out}>
            {a.out}
          </div>
          {props.lines.length > 0 && (
            <pre className="mono n-dim" style={{ whiteSpace: 'pre-wrap', margin: 0 }}>
              {props.lines.join('\n')}
            </pre>
          )}
        </details>
      )}
    </>
  )
}

// Balancer is the Monitoring period and the grid of the mock-up: one square per room type and
// night, the big number V5's or OPERA Cloud's, the other side under it where they differ.
const weekdays = ['Su', 'Mo', 'Tu', 'We', 'Th', 'Fr', 'Sa']
function weekday(night: string): string {
  return weekdays[new Date(night + 'T12:00:00Z').getUTCDay()]
}

function Balancer(props: { a: AvailOut; cell?: Pick; picked: boolean; onCell: (c: Pick) => void }) {
  const all = props.a.nights
  const types = props.a.roomTypes
  const [start, setStart] = useState(() => Math.max(0, all.findIndex((x) => x.cells.some((c) => c.diff))))
  const [len, setLen] = useState(14)
  const [view, setView] = useState<'v5' | 'oc'>('v5')
  const [only, setOnly] = useState(false)
  const [editing, setEditing] = useState(false)
  const [draft, setDraft] = useState({ from: '', to: '' })
  const from = Math.min(start, Math.max(0, all.length - 1))
  const to = Math.min(all.length - 1, from + len - 1)
  const differs = (i: number) => all[i].cells.some((c) => c.diff)
  let idx: number[] = []
  for (let i = from; i <= to; i++) idx.push(i)
  if (only) idx = idx.filter(differs)
  const discShown = idx.filter(differs).length
  const setRange = (a: number, b: number) => {
    const lo = Math.max(0, Math.min(a, b))
    const hi = Math.min(all.length - 1, Math.max(a, b))
    setStart(lo)
    setLen(hi - lo + 1)
  }
  const indexOf = (date: string) => {
    const i = all.findIndex((x) => x.night >= date)
    return i < 0 ? all.length - 1 : i
  }
  const label = short(all[from].night) + ' – ' + day(all[to].night) + ' · ' + (to - from + 1) + ' nights'
  const presets = [7, 14, 30]
  // Room types opened (+) into their V5, OPERA Cloud and Difference rows (user, 2026-11-12).
  const [opened, setOpened] = useState<Set<string>>(new Set())
  const allOpen = types.length > 0 && types.every((r) => opened.has(r.code))
  const toggle = (code: string) =>
    setOpened((o) => {
      const next = new Set(o)
      if (next.has(code)) next.delete(code)
      else next.add(code)
      return next
    })

  return (
    <>
      <Section id="av-period" title="Monitoring period" summary={label}>
        <div className="av-period">
          <button
            type="button"
            className="av-period-btn"
            aria-expanded={editing}
            onClick={() => {
              setDraft({ from: all[from].night, to: all[to].night })
              setEditing(!editing)
            }}
          >
            <svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true">
              <rect x="2" y="3" width="12" height="11" rx="2" fill="none" stroke="currentColor" strokeWidth="1.5" />
              <path d="M2 6.5h12M5 1.5v3M11 1.5v3" stroke="currentColor" strokeWidth="1.5" />
            </svg>
            {label}
          </button>
          {presets.map((p) => (
            <button key={p} type="button" className={'av-chip' + (to - from + 1 === p ? ' on' : '')} onClick={() => setRange(from, from + p - 1)}>
              {p} nights
            </button>
          ))}
          <button type="button" className="av-chip" aria-label="Earlier nights" disabled={from === 0} onClick={() => setRange(from - len, from - 1)}>
            ◀
          </button>
          <button type="button" className="av-chip" aria-label="Later nights" disabled={to >= all.length - 1} onClick={() => setRange(to + 1, to + len)}>
            ▶
          </button>
        </div>
        {editing && (
          <div className="av-cal">
            <label>
              First night
              <input type="date" value={draft.from} min={all[0].night} max={all[all.length - 1].night} onChange={(e) => setDraft((d) => ({ ...d, from: e.target.value }))} />
            </label>
            <label>
              Last night
              <input type="date" value={draft.to} min={all[0].night} max={all[all.length - 1].night} onChange={(e) => setDraft((d) => ({ ...d, to: e.target.value }))} />
            </label>
            <span className="n-dim">
              The report holds {day(all[0].night)} to {day(all[all.length - 1].night)}.
            </span>
            <span style={{ flex: 1 }} />
            <button type="button" className="av-btn" onClick={() => setEditing(false)}>
              Cancel
            </button>
            <button
              type="button"
              className="av-btn primary"
              disabled={!draft.from || !draft.to}
              onClick={() => {
                setRange(indexOf(draft.from), indexOf(draft.to))
                setEditing(false)
              }}
            >
              Show this period
            </button>
          </div>
        )}
      </Section>

      <Section
        id="av-grid"
        flush
        title="Rooms available by room type and night"
        summary={discShown + ' of ' + idx.length + ' nights shown have a discrepancy'}
        actions={
          <>
            <button type="button" className="av-chip" onClick={() => setOpened(allOpen ? new Set() : new Set(types.map((r) => r.code)))} title="Show the V5, OPERA Cloud and Difference rows of every room type">
              {allOpen ? '− Collapse all' : '+ Expand all'}
            </button>
            <span className="av-sep" />
            <span className="av-sub">Big number:</span>
            {(
              [
                ['v5', 'V5'],
                ['oc', 'OPERA Cloud'],
              ] as const
            ).map(([id, l]) => (
              <button key={id} type="button" className={'av-chip' + (view === id ? ' on' : '')} aria-pressed={view === id} onClick={() => setView(id)}>
                {l}
              </button>
            ))}
            <span className="av-sep" />
            <button type="button" className={'av-chip' + (only ? ' on bad' : '')} aria-pressed={only} onClick={() => setOnly(!only)}>
              Only nights with a discrepancy
            </button>
          </>
        }
      >
        <p className="av-sub av-pad">Click a square for the calculation; open a room type (+) for its V5, OPERA Cloud and Difference rows.</p>
        <div className="av-gridbox">
          {idx.length === 0 ? (
            <p className="av-sub" style={{ padding: '8px 20px' }}>
              No night with a discrepancy in this period.
            </p>
          ) : (
            <table className="av-grid">
              <thead>
                <tr>
                  <th className="av-rt">Room type</th>
                  {idx.map((i) => (
                    <th key={all[i].night} className={differs(i) ? 'disc' : ''} title={day(all[i].night)}>
                      {weekday(all[i].night)}
                      <br />
                      {short(all[i].night)}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {types.map((rt, t) => {
                  const isOpen = opened.has(rt.code)
                  const sub = (label: string, val: (c: (typeof all)[number]['cells'][number]) => string, diffRow = false) => (
                    <tr key={rt.code + label} className="av-subrow">
                      <th scope="row" className="av-rt av-sublabel">
                        {label}
                      </th>
                      {idx.map((i) => {
                        const c = all[i].cells[t]
                        return (
                          <td key={all[i].night} className={diffRow && c.diff ? 'bad' : ''}>
                            {val(c)}
                          </td>
                        )
                      })}
                    </tr>
                  )
                  return [
                    <tr key={rt.code}>
                      <th scope="row" className="av-rt mono">
                        <button type="button" className="av-exp" aria-expanded={isOpen} aria-label={(isOpen ? 'Close ' : 'Open ') + rt.code} onClick={() => toggle(rt.code)}>
                          {isOpen ? '−' : '+'}
                        </button>
                        {rt.code}
                      </th>
                      {idx.map((i) => {
                        const c = all[i].cells[t]
                        const night = all[i].night
                        const read = c.oc !== undefined
                        const disc = read && !!c.diff
                        const overOC = disc && (c.oc ?? 0) < 0
                        const cls = !read ? 'unread' : overOC ? 'over' : disc ? 'disc' : c.v5 < 0 ? 'neg' : 'ok'
                        const sel = props.cell?.roomType === rt.code && props.cell?.night === night
                        const main = view === 'v5' || !read ? c.v5 : c.oc
                        const other = !disc ? '' : view === 'v5' ? 'OC ' + c.oc : 'V5 ' + c.v5
                        return (
                          <td key={night}>
                            <button
                              type="button"
                              className={'av-sq ' + cls + (sel ? ' sel' : '')}
                              aria-label={rt.code + ' ' + day(night) + ': V5 ' + c.v5 + (read ? ', OPERA Cloud ' + c.oc + (disc ? ', discrepancy' : '') : ', OPERA Cloud not read')}
                              aria-pressed={sel && props.picked}
                              onClick={() => props.onCell({ roomType: rt.code, night })}
                            >
                              <span className="av-sq-main">{main}</span>
                              {other && <span className="av-sq-sub">{other}</span>}
                            </button>
                          </td>
                        )
                      })}
                    </tr>,
                    ...(isOpen
                      ? [
                          sub('V5', (c) => String(c.v5)),
                          sub('OPERA Cloud', (c) => (c.oc === undefined ? '—' : String(c.oc))),
                          sub('Difference', (c) => (c.diff === undefined ? '—' : signed(c.diff)), true),
                        ]
                      : []),
                  ]
                })}
              </tbody>
            </table>
          )}
        </div>
        <div className="av-legend">
          <span>
            <i className="av-sw ok" />
            Matches V5
          </span>
          <span>
            <i className="av-sw disc" />
            Discrepancy: small line shows the other side
          </span>
          <span>
            <i className="av-sw neg" />
            Overbooked in V5 too (negative, matches)
          </span>
          <span>
            <i className="av-sw over" />
            Discrepancy that overbooks OPERA Cloud
          </span>
          <span>
            <i className="av-sw unread" />
            Not read from OPERA Cloud
          </span>
          <span>Difference = OPERA Cloud − V5</span>
        </div>
      </Section>
    </>
  )
}

// Detail is the selected square: V5, the causes of the difference and OPERA Cloud side by side,
// the reservations of that night, and a note when a side is overbooked.
function Detail(props: { a: AvailOut; cell: Pick; b?: CellBalance; onPost: () => void; onTracking: () => void }) {
  const { a, cell, b } = props
  const t = a.roomTypes.findIndex((r) => r.code === cell.roomType)
  const x = a.nights.find((y) => y.night === cell.night)
  const c = t >= 0 ? x?.cells[t] : undefined
  if (!c) return null
  const read = c.oc !== undefined
  const same = read && !c.diff
  const resvs = reservationsFor(a.balance, 'all', cell)
  const verdict = !read ? 'OPERA Cloud not read' : same ? 'Matches V5' : 'Discrepancy: OPERA Cloud ' + (c.diff! > 0 ? n(c.diff!) + ' more' : n(-c.diff!) + ' fewer') + ' free'
  let note = ''
  let noteTone = 'warn'
  if (read && c.v5 >= 0 && c.oc! < 0) {
    note = 'New overbooking caused by the migration: V5 has ' + c.v5 + ' free, OPERA Cloud shows ' + c.oc + '. Fix the causes below and the overbooking disappears.'
    noteTone = 'bad'
  } else if (c.v5 < 0) {
    note = 'V5 is overbooked here (' + c.v5 + '). OPERA Cloud must accept the same overbooking, otherwise the last reservations of this night fail to post.'
    if (read && c.oc! < c.v5) noteTone = 'bad'
  }
  const rt = a.roomTypes[t]
  return (
    <Section id="av-detail" title={cell.roomType + ' · night of ' + day(cell.night)} summary={<span className={'av-pill big ' + (!read ? 'warn' : same ? 'ok' : 'bad')}>{verdict}</span>}>
      <div className="av-det">
        <div className="av-box">
          <span className="av-box-k">V5 report</span>
          <span className="av-box-v">{c.v5}</span>
          <span className="av-sub">Rooms Available as printed in the report{rt && !rt.onlyInCloud ? ' (' + rt.v5Types.join(' + ') + ')' : ''}</span>
        </div>
        <div className="av-box">
          <span className="av-box-k">Why they differ</span>
          {!a.balance ? (
            <span className="av-sub">Choose the future reservations extract to see the causes.</span>
          ) : !b ? (
            <span className="av-sub">No difference and no cause on this night.</span>
          ) : (
            <>
              {Object.entries(b.causes).map(([k, d]) => (
                <span key={k} className="av-kv">
                  <span>{causeLabel[k] ?? k}</span>
                  <span>{signed(d)}</span>
                </span>
              ))}
              <span className="av-kv">
                <span>Cause not defined</span>
                <span>{signed(b.notExplained)}</span>
              </span>
              <span className="av-kv av-kv-total">
                <span>OPERA Cloud minus V5</span>
                <span>{signed(b.diff)}</span>
              </span>
            </>
          )}
        </div>
        <div className={'av-box' + (read && !same ? ' bad' : '')}>
          <span className="av-box-k">OPERA Cloud</span>
          <span className="av-box-v">{read ? c.oc : '—'}</span>
          <span className="av-sub">{read ? 'Max. Available Rooms' : 'Refresh from OPERA Cloud to read this night'}</span>
        </div>
      </div>
      {resvs.length > 0 && (
        <div className="av-items">
          <span className="av-box-k">Reservations that change this night ({n(resvs.length)})</span>
          {resvs.slice(0, 50).map((r) => (
            <div key={r.cause + (r.v5Id ?? '') + (r.ocId ?? '')} className="av-item">
              <span>
                <span className="mono">{r.v5Confirmation || r.v5Id || r.ocConfirmation || r.ocId || '—'}</span> · {day(r.arrival)} – {day(r.departure)} · {causeLabel[r.cause] ?? r.cause}: {causeNext[r.cause]}
              </span>
              <button type="button" className="av-link" onClick={r.cause === 'missing' ? props.onPost : props.onTracking}>
                {r.cause === 'missing' ? 'Go to Step 5 Post' : 'Open in Reservation tracking'}
              </button>
            </div>
          ))}
          {resvs.length > 50 && <span className="av-sub">and {n(resvs.length - 50)} more</span>}
        </div>
      )}
      {note && (
        <div role="note" className={'av-note ' + noteTone}>
          {note}
        </div>
      )}
    </Section>
  )
}

// Why is Why it does not balance: every cause, how it is found, its room nights and where to go.
function Why(props: { rows: WhyRow[]; bal?: Balance; difference: number; diffNights: number; cause: string; onRow: (r: WhyRow) => void; onTracking: () => void }) {
  const b = props.bal
  const blockNote = !!b?.blocks?.some((x) => !x.statusType)
  return (
    <Section
      id="av-why"
      flush
      title="Why it does not balance"
      hint="Every room night of difference under one cause: hotel-level causes first, then each reservation under its first problem. What is left is Cause not defined and should be 0. Reservation tracking lists every problem of each reservation. Reservations not posted that are in a deducting block still holding their room change nothing; posted reservations whose arrival dates were never read back are not counted."
      summary={n(props.difference) + ' room nights · ' + n(props.rows.find((r) => r.key === 'notDefined')?.roomNights ?? 0) + ' cause not defined'}
    >
      <div className="av-why-head">
        <p>
          The tool rebuilds each night with a discrepancy from both sides and puts every room night under one cause. {n(props.difference)} room nights have a discrepancy on {n(props.diffNights)} night
          {props.diffNights === 1 ? '' : 's'}.
        </p>
      </div>
      <div className="av-gridbox">
        <table className="av-why">
          <thead>
            <tr>
              <th>Cause</th>
              <th>How it is found</th>
              <th className="num">Room nights</th>
              <th>Go to</th>
            </tr>
          </thead>
          <tbody>
            {props.rows.map((r) => {
              const bad = (r.roomNights ?? 0) > 0 || r.action === 'extract'
              return (
                <tr key={r.key} className={props.cause === r.key ? 'sel' : ''}>
                  <td>
                    <i className={'av-dot ' + (bad ? 'bad' : 'ok')} /> <span className={r.strong ? 'strong' : 'name'}>{r.label}</span>
                    {r.todo && <div className="av-sub">{r.todo}</div>}
                  </td>
                  <td className="av-how">{r.how}</td>
                  <td className="num" title={r.net !== undefined ? 'Net (OPERA Cloud minus V5) ' + signed(r.net) : undefined}>
                    {r.roomNights === undefined ? '' : n(r.roomNights)}
                  </td>
                  <td style={{ whiteSpace: 'nowrap' }}>
                    {r.action === 'filter' && r.reservations ? (
                      <button type="button" className="av-link" onClick={() => props.onRow(r)}>
                        {n(r.reservations)} reservation{r.reservations === 1 ? '' : 's'}
                      </button>
                    ) : r.action === 'map' ? (
                      <button type="button" className="av-link" onClick={() => props.onRow(r)}>
                        Step 3 Map
                      </button>
                    ) : r.action === 'extract' ? (
                      <button type="button" className="av-link" onClick={() => props.onRow(r)}>
                        Choose the extract
                      </button>
                    ) : null}
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
      {(blockNote || (b && (b.heldByBlock > 0 || b.notReadBack > 0))) && (
        <div className="av-why-notes">
          {blockNote && (
            <span>
              Block statuses not configured
              <Hint text="Some block statuses have no OPERA Cloud configuration in the hotel's cloud lists: use Load cloud lists on the Map step to read it (read-only); until then DEF and ACT deduct." />
            </span>
          )}
          {b && b.heldByBlock > 0 && <span>{n(b.heldByBlock)} not posted, held by their block</span>}
          {b && b.notReadBack > 0 && (
            <span>
              {n(b.notReadBack)} posted, not read back:{' '}
              <a href="#" onClick={(e) => (e.preventDefault(), props.onTracking())}>
                Open Reservation tracking
              </a>
            </span>
          )}
        </div>
      )}
    </Section>
  )
}

function Blocks(props: { blocks: BlockRow[] }) {
  const b = props.blocks
  return (
    <Part id="av-blocks" title="V5 blocks" summary={n(b.filter((x) => x.deducts).length) + ' take rooms from availability, ' + n(b.filter((x) => !x.deducts).length) + ' do not'}>
      <div className="n-tablebox" style={{ maxHeight: 280 }}>
        <table className="n-table">
          <thead>
            <tr>
              <th>Block</th>
              <th>V5 status</th>
              <th>V5 reservation type</th>
              <th>OPERA Cloud status</th>
              <th>Configured as</th>
              <th>Deducts</th>
              <th>Decided by</th>
            </tr>
          </thead>
          <tbody>
            {b.map((x) => (
              <tr key={x.code}>
                <td className="mono">{x.code}</td>
                <td className="mono">{x.v5Status || '—'}</td>
                <td className="mono">{x.reservationType || '—'}</td>
                <td className="mono">{x.cloudStatus || '—'}</td>
                <td>{x.statusType || '—'}</td>
                <td>{x.deducts ? 'Yes' : 'No'}</td>
                <td>{x.decidedBy}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Part>
  )
}

function V5CheckCard(props: { c: NonNullable<Balance['v5Check']>; known: Balance['known']; v5Date: string }) {
  const c = props.c
  return (
    <Part
      id="av-v5check"
      title="Is every V5 booking in the extract file?"
      hint={
        'Per V5 room type and night: rooms − out of order (on ' +
        day(props.v5Date) +
        ' only, as the Room Status report prints it) − room nights sold in the extract' +
        (props.known.blocks ? ' − block rooms not picked up' : '') +
        ' should give the V5 figure.' +
        (props.known.blocks ? '' : ' Without the V5 block files, rooms held by blocks are not found in the extract file.') +
        " Guests already in house before the extract's first arrival are not in it either."
      }
      summary={<Pill tone={c.remainder ? 'warn' : 'ok'}>{c.remainder ? extractGap(c.rows) : 'Yes'}</Pill>}
    >
      <p>
        {n(c.explained)} of {n(c.cells)} room type nights found in the extract file.
      </p>
      {c.rows.length > 0 && (
        <div className="n-tablebox" style={{ maxHeight: 300 }}>
          <table className="n-table">
            <thead>
              <tr>
                <th>Night</th>
                <th>V5 room type</th>
                <th>Report</th>
                <th>Rooms</th>
                <th>Out of order</th>
                <th>Sold</th>
                <th>Blocks</th>
                <th>Computed</th>
                <th>Difference</th>
              </tr>
            </thead>
            <tbody>
              {c.rows.slice(0, shown).map((r) => (
                <tr key={r.night + r.roomType}>
                  <td style={{ whiteSpace: 'nowrap' }}>{day(r.night)}</td>
                  <td className="mono">{r.roomType}</td>
                  <td className="mono">{n(r.report)}</td>
                  <td className="mono">{n(r.rooms)}</td>
                  <td className="mono">{n(r.outOfOrder)}</td>
                  <td className="mono">{n(r.sold)}</td>
                  <td className="mono">{n(r.blocks)}</td>
                  <td className="mono">{n(r.computed)}</td>
                  <td className="mono">{signed(r.remainder)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Part>
  )
}
