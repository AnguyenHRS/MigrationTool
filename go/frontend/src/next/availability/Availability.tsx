// Availability balance (phase 20g1): the V5 availability report next to OPERA Cloud's
// AvailableRooms per cloud room type and night. `monitor availability` compares offline with the
// saved read-back; "Read back again" adds --refresh, which reads the business date and the
// availability with GETs only. AvailableRooms includes overbooking, so a different overbooking
// setup shows as a difference. Why a night differs (the reservations behind it) comes with 20g2.
// The monitor never posts.
import { useEffect, useMemo, useRef, useState } from 'react'
import { App, errorText, EventsOn, failure, output, Result } from '../../api'
import { Pill } from '../parts'

interface Cell {
  roomType: string
  v5: number
  oc?: number
  diff?: number
}
interface RoomType {
  code: string
  v5Types: string[]
  onlyInCloud?: boolean
  nightsDiffer: number
  net: number
  difference: number
}
interface AvailOut {
  reportFirst: string
  reportLast: string
  from: string
  to: string
  businessDate: string
  dateSource: 'cloud' | 'today'
  summary: { nights: number; roomTypes: number; cells: number; same: number; differ: number; notRead: number; difference: number; unmapped: number; pastNights: number; outsideRange: number }
  roomTypes: RoomType[]
  unmapped: { v5Type: string; problem: string; roomNights: number }[]
  differences: { night: string; roomType: string; v5Types: string; v5: number; oc: number; diff: number }[]
  nights: { night: string; cells: Cell[] }[]
  readback: { from: string; to: string; readAt: string; businessDate?: string }[]
  out: string
  run?: string
}

const monthNames = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
function day(d: string): string {
  const [y, m, dd] = d.split('-')
  if (!y || !m || !dd) return d || '—'
  return dd + ' ' + monthNames[Number(m) - 1] + ' ' + y
}
function monthLabel(m: string): string {
  const [y, mm] = m.split('-')
  return monthNames[Number(mm) - 1] + ' ' + y
}
function readTime(at: string): string {
  const d = new Date(at)
  return isNaN(d.getTime()) ? at : d.toLocaleString(undefined, { day: '2-digit', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' })
}
const n = (x: number) => x.toLocaleString('en-US')
const signed = (x: number) => (x > 0 ? '+' : '') + n(x)
const base = (p: string) => p.split(/[\\/]/).pop() ?? p
const shownDifferences = 300

export default function Availability(props: { active: boolean; onMap: () => void; onTracking: () => void }) {
  const [report, setReport] = useState('')
  const [loaded, setLoaded] = useState(false)
  const [a, setA] = useState<AvailOut>()
  const [month, setMonth] = useState('')
  const [busy, setBusy] = useState('')
  const [err, setErr] = useState('')
  const [lines, setLines] = useState<string[]>([])
  const listening = useRef(false)
  const ran = useRef(false)
  useEffect(() => EventsOn('log', (l: string) => listening.current && setLines((ls) => [...ls, l])), [])

  useEffect(() => {
    App.AvailabilityFile()
      .then((f) => setReport(f ?? ''))
      .catch(() => undefined)
      .finally(() => setLoaded(true))
  }, [])
  useEffect(() => {
    if (!loaded) return
    App.SetAvailabilityFile(report).catch(() => undefined)
  }, [report, loaded])

  const run = async (label: string, f: () => Promise<Result>) => {
    setBusy(label)
    setErr('')
    setLines([])
    listening.current = true
    try {
      const r = await f()
      const stop = failure(r)
      if (stop) setErr(stop)
      else setA(output<AvailOut>(r))
    } catch (e) {
      setErr(errorText(e))
    }
    listening.current = false
    setBusy('')
  }
  const compare = () => run('Comparing', () => App.Availability(report))
  const refresh = () => run('Reading OPERA Cloud', () => App.AvailabilityRefresh(report))
  // The first visit with a remembered report compares at once (offline, no cloud call).
  useEffect(() => {
    if (props.active && loaded && report && !ran.current) {
      ran.current = true
      compare()
    }
  }, [props.active, loaded, report])

  const pick = async () => {
    try {
      const p = await App.OpenAvailabilityReport(report)
      if (p) setReport(p)
    } catch (e) {
      setErr(errorText(e))
    }
  }

  // Months of the compared nights, with their differing cells, for the grid's month chips.
  const months = useMemo(() => {
    const m = new Map<string, number>()
    for (const night of a?.nights ?? []) {
      const k = night.night.slice(0, 7)
      m.set(k, (m.get(k) ?? 0) + night.cells.filter((c) => c.diff !== undefined && c.diff !== 0).length)
    }
    return [...m.entries()].map(([month, differ]) => ({ month, differ }))
  }, [a])
  useEffect(() => {
    if (months.length && !months.some((m) => m.month === month)) setMonth((months.find((m) => m.differ > 0) ?? months[0]).month)
  }, [months])

  const s = a?.summary
  const lastRead = a?.readback.length ? a.readback[a.readback.length - 1] : undefined
  const tone = !s ? 'idle' : s.differ > 0 || s.unmapped > 0 ? 'bad' : s.notRead > 0 ? 'warn' : 'ok'

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <div className="n-row" style={{ justifyContent: 'space-between', alignItems: 'flex-start' }}>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 6, maxWidth: 720 }}>
          <h1>Availability balance</h1>
          <p>Rooms still available per room type and night: the V5 availability report next to OPERA Cloud. Overbooking counts on both sides, so it has to match too.</p>
        </div>
        <div className="n-row">
          <span className="n-dim">{lastRead ? 'OPERA Cloud read ' + readTime(lastRead.readAt) : 'OPERA Cloud not read yet'}</span>
          <button type="button" className="n-btn" disabled={!report || !!busy} onClick={refresh} title="Read the business date and the availability of every room type for the report's nights from OPERA Cloud (GETs only), save it, then compare. Nothing is sent.">
            Read back again
          </button>
        </div>
      </div>

      <section className="n-card" style={{ alignItems: 'stretch' }}>
        <div className="n-row">
          <span style={{ fontWeight: 600, minWidth: 150 }}>V5 availability report</span>
          <span className="mono" style={{ overflowWrap: 'anywhere', flex: 1 }} title={report}>
            {report ? base(report) : 'No report chosen (detail_avail*.txt, saved as delimited data)'}
          </span>
          <button type="button" className="n-btn" disabled={!!busy} onClick={pick}>
            Choose…
          </button>
        </div>
        <div className="n-row">
          <button type="button" className="n-btn primary" disabled={!report || !!busy} onClick={compare} title="Compare the report with the saved OPERA Cloud availability. No cloud call.">
            {busy || 'Compare'}
          </button>
          {a && (
            <span className="n-dim">
              Report {day(a.reportFirst)} – {day(a.reportLast)} · business date {day(a.businessDate)} ({a.dateSource === 'cloud' ? 'OPERA Cloud' : 'today, until a read back'}) · files in {base(a.out)}
            </span>
          )}
        </div>
        {err && <div className="n-msg err">{err}</div>}
        {busy && lines.length > 0 && <div className="n-dim mono">{lines[lines.length - 1]}</div>}
      </section>

      {a && s && (
        <>
          <section className="n-card" style={{ alignItems: 'stretch' }} aria-label="Result">
            <div className="n-row">
              <h2>{s.nights ? 'Nights ' + day(a.from) + ' – ' + day(a.to) : 'No night to compare'}</h2>
              <Pill tone={tone}>{tone === 'ok' ? 'V5 and OPERA Cloud match' : tone === 'bad' ? 'Differences' : tone === 'warn' ? 'Not read back' : 'Not compared'}</Pill>
            </div>
            <div className="n-tiles">
              <Tile label="Nights compared" value={s.nights} />
              <Tile label="Room types" value={s.roomTypes} />
              <Tile label="Same" value={s.same} tone={s.same ? 'ok' : undefined} />
              <Tile label="Room type nights that differ" value={s.differ} tone={s.differ ? 'bad' : undefined} />
              <Tile label="Room nights of difference" value={s.difference} tone={s.difference ? 'bad' : undefined} />
              <Tile label="Not read back" value={s.notRead} tone={s.notRead ? 'warn' : undefined} />
            </div>
            {s.notRead > 0 && <p>{n(s.notRead)} room type nights were never read from OPERA Cloud, so they are not compared. Read back again to read them.</p>}
            {s.pastNights > 0 && <p>{n(s.pastNights)} nights of the report are before the business date and left out.</p>}
            {s.differ > 0 && (
              <p>
                A difference is OPERA Cloud minus V5: + means OPERA Cloud has more rooms to sell. Reservations not posted or posted differently change it; see{' '}
                <a href="#" onClick={(e) => (e.preventDefault(), props.onTracking())}>
                  Reservation tracking
                </a>
                . A different overbooking or sell limit in OPERA Cloud shows here too.
              </p>
            )}
          </section>

          {a.unmapped.length > 0 && (
            <section className="n-card" style={{ alignItems: 'stretch' }} aria-label="V5 room types without a cloud room type">
              <h2>V5 room types without a cloud room type</h2>
              <p>Their rooms are in no column below. Map them, then compare again.</p>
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
              <div className="n-row">
                <button type="button" className="n-btn" onClick={props.onMap}>
                  Go to Step 3 Map
                </button>
              </div>
            </section>
          )}

          {a.roomTypes.length > 0 && (
            <section className="n-card" style={{ alignItems: 'stretch' }} aria-label="By room type">
              <h2>By room type</h2>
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
            </section>
          )}

          {a.nights.length > 0 && (
            <section className="n-card" style={{ alignItems: 'stretch' }} aria-label="Per night">
              <h2>Per night</h2>
              <div className="n-row" role="group" aria-label="Month">
                {months.map((m) => (
                  <button key={m.month} type="button" className={'n-chip' + (month === m.month ? ' on' : '') + (m.differ ? ' n-chip-bad' : '')} aria-pressed={month === m.month} onClick={() => setMonth(m.month)}>
                    {monthLabel(m.month)}
                    {m.differ ? ' · ' + n(m.differ) : ''}
                  </button>
                ))}
              </div>
              <p className="n-dim">Each cell: V5 rooms available; where OPERA Cloud differs, its figure follows the arrow.</p>
              <Grid a={a} month={month} />
            </section>
          )}

          {a.differences.length > 0 && (
            <section className="n-card" style={{ alignItems: 'stretch' }} aria-label="Differences">
              <h2>Differences</h2>
              {a.differences.length > shownDifferences && (
                <p className="n-dim">
                  The first {n(shownDifferences)} of {n(a.differences.length)}; availability.csv in {base(a.out)} has them all.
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
                    {a.differences.slice(0, shownDifferences).map((d) => (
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
            </section>
          )}
        </>
      )}
    </div>
  )
}

function Tile(props: { label: string; value: number; tone?: 'ok' | 'warn' | 'bad' }) {
  return (
    <div className={'n-tile' + (props.tone ? ' ' + props.tone : '')}>
      <span className="n-tile-n mono">{n(props.value)}</span>
      <span>{props.label}</span>
    </div>
  )
}

// Grid shows one month: a row per cloud room type, a column per night.
function Grid(props: { a: AvailOut; month: string }) {
  const nights = props.a.nights.filter((x) => x.night.startsWith(props.month))
  if (nights.length === 0) return null
  return (
    <div className="n-tablebox">
      <table className="n-table n-avgrid">
        <thead>
          <tr>
            <th>Room type</th>
            {nights.map((x) => (
              <th key={x.night} className="mono" title={day(x.night)}>
                {x.night.slice(8)}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {props.a.roomTypes.map((rt, i) => (
            <tr key={rt.code}>
              <th scope="row" className="mono">
                {rt.code}
              </th>
              {nights.map((x) => {
                const c = x.cells[i]
                const differs = c.diff !== undefined && c.diff !== 0
                const title = day(x.night) + ' ' + rt.code + ': V5 ' + c.v5 + (c.oc === undefined ? ', OPERA Cloud not read' : ', OPERA Cloud ' + c.oc + (differs ? ' (' + signed(c.diff!) + ')' : ''))
                return (
                  <td key={x.night} className={'mono' + (differs ? ' av-diff' : c.oc === undefined ? ' av-unread' : '')} title={title}>
                    {c.v5}
                    {differs ? '→' + c.oc : ''}
                  </td>
                )
              })}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
