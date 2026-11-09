// Availability balance (phases 20g1, 20g2): the V5 availability report next to OPERA Cloud's
// AvailableRooms per cloud room type and night. `monitor availability` compares offline with the
// saved read-back; "Read back again" adds --refresh, which reads the business date and the
// availability with GETs only. AvailableRooms includes overbooking, so a different overbooking
// setup shows as a difference. With the V5 future reservations extract (20g2) every room night of
// difference is put under one cause (hotel level first, then each reservation under its first
// problem, the rest "Not explained", decisions.md 2026-11-07); the Room Type and Room Status
// reports and the V5 block files add the hotel-level causes and the V5 check (does the extract
// explain the V5 report). The monitor never posts.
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
interface CellBalance {
  night: string
  roomType: string
  diff: number
  causes: Record<string, number>
  notExplained: number
}
interface Effect {
  roomType: string
  from: string
  to: string
  delta: number
}
interface BalanceResv {
  cause: string
  v5Id?: string
  v5Confirmation?: string
  ocId?: string
  ocConfirmation?: string
  arrival: string
  departure: string
  roomType: string
  net: number
  effects: Effect[]
}
interface V5CheckRow {
  night: string
  roomType: string
  report: number
  rooms: number
  outOfOrder: number
  sold: number
  blocks: number
  computed: number
  remainder: number
}
interface Balance {
  known: { roomTypes: boolean; outOfOrder: boolean; blocks: boolean; details: boolean }
  v5BusinessDate: string
  causes: { cause: string; label: string; net: number; roomNights: number; reservations?: number }[]
  notExplained: number
  cells: CellBalance[]
  reservations: BalanceResv[]
  heldByBlock: number
  blocks?: { code: string; v5Status: string; reservationType?: string; cloudStatus?: string; statusType?: string; deducts: boolean; decidedBy: string }[]
  notReadBack: number
  v5Check?: { cells: number; explained: number; remainder: number; rows: V5CheckRow[] }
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
  balance?: Balance
  out: string
  run?: string
}
interface Files {
  report: string
  extract: string
  roomTypes: string
  roomStatus: string
  blocks: string
}
type Input = keyof Files

const inputs: { key: Input; label: string; empty: string }[] = [
  { key: 'report', label: 'V5 availability report', empty: 'Required: detail_avail*.txt, saved as delimited data' },
  { key: 'extract', label: 'Future reservations', empty: 'Optional: the V5 extract (.xlsx or .csv) explains each difference' },
  { key: 'roomTypes', label: 'Room Type report', empty: 'Optional: Room_type.txt, the rooms per room type' },
  { key: 'roomStatus', label: 'Room Status report', empty: 'Optional: Room_Status.txt, the out of order rooms' },
  { key: 'blocks', label: 'V5 block files', empty: 'Optional: a folder of OXI block files, the block grids' },
]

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
const shown = 300
const causeLabel: Record<string, string> = {
  rooms: 'Rooms per room type differ',
  outOfOrder: 'Out of order rooms differ',
  overbooking: 'Overbooking in OPERA Cloud',
  blocks: 'Block rooms not picked up differ',
  missing: 'Not posted',
  extra: 'Only in OPERA Cloud',
  cancelled: 'Cancelled in V5, active in OPERA Cloud',
  roomType: 'Room type differs',
  dates: 'Dates differ',
  share: 'Share not joined',
  status: 'Status differs',
  other: 'Other difference',
}
// What to do about each cause; the monitor itself changes nothing.
const causeNext: Record<string, string> = {
  rooms: 'Set the rooms of the room type in OPERA Cloud (or correct the room type mapping).',
  outOfOrder: 'Put the rooms out of order in OPERA Cloud (Post migration, out of order utility).',
  overbooking: 'Set the room type overbooking in OPERA Cloud like V5.',
  blocks: 'Check the block grid in OPERA Cloud against V5.',
  missing: 'Post it (Step 5 Post).',
  extra: 'Not from V5: cancel it in OPERA Cloud if it is a test booking.',
  cancelled: 'Post the cancellation with Cancellation sync on.',
  roomType: 'Send a new OXI export and post it with Update changed records on.',
  dates: 'Send a new OXI export and post it with Update changed records on.',
  share: 'Post again with Combine shares on.',
  status: 'Check the status in both systems.',
  other: 'Compare the reservation in Reservation tracking.',
}

function covers(e: Effect, roomType: string, night: string): boolean {
  return e.roomType === roomType && night >= e.from && night <= e.to
}

export default function Availability(props: { active: boolean; onMap: () => void; onTracking: () => void; onPost: () => void }) {
  const [files, setFiles] = useState<Files>({ report: '', extract: '', roomTypes: '', roomStatus: '', blocks: '' })
  const [loaded, setLoaded] = useState(false)
  const [a, setA] = useState<AvailOut>()
  const [month, setMonth] = useState('')
  const [cell, setCell] = useState<{ roomType: string; night: string }>()
  const [cause, setCause] = useState('all')
  const [busy, setBusy] = useState('')
  const [err, setErr] = useState('')
  const [lines, setLines] = useState<string[]>([])
  const listening = useRef(false)
  const ran = useRef(false)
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
        setA(output<AvailOut>(r))
        setCell(undefined)
      }
    } catch (e) {
      setErr(errorText(e))
    }
    listening.current = false
    setBusy('')
  }
  const compare = () => run('Comparing', () => App.Availability(files))
  const refresh = () => run('Reading OPERA Cloud', () => App.AvailabilityRefresh(files))
  // The first visit with a remembered report compares at once (offline, no cloud call).
  useEffect(() => {
    if (props.active && loaded && files.report && !ran.current) {
      ran.current = true
      compare()
    }
  }, [props.active, loaded, files.report])

  const pick = async (key: Input) => {
    try {
      const p = await App.OpenAvailabilityInput(key, files[key] || files.report)
      if (p) setFiles((f) => ({ ...f, [key]: p }))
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
  const cellBalance = useMemo(() => {
    const m = new Map<string, CellBalance>()
    for (const c of a?.balance?.cells ?? []) m.set(c.roomType + '|' + c.night, c)
    return m
  }, [a])

  const s = a?.summary
  const bal = a?.balance
  const lastRead = a?.readback.length ? a.readback[a.readback.length - 1] : undefined
  const tone = !s ? 'idle' : s.differ > 0 || s.unmapped > 0 ? 'bad' : s.notRead > 0 ? 'warn' : 'ok'
  const selected = cell ? cellBalance.get(cell.roomType + '|' + cell.night) : undefined
  const resvs = (bal?.reservations ?? []).filter((r) => (cause === 'all' || r.cause === cause) && (!cell || r.effects.some((e) => covers(e, cell.roomType, cell.night))))

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <div className="n-row" style={{ justifyContent: 'space-between', alignItems: 'flex-start' }}>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 6, maxWidth: 720 }}>
          <h1>Availability balance</h1>
          <p>Rooms still available per room type and night: the V5 availability report next to OPERA Cloud, and why each night differs. Overbooking counts on both sides, so it has to match too.</p>
        </div>
        <div className="n-row">
          <span className="n-dim">{lastRead ? 'OPERA Cloud read ' + readTime(lastRead.readAt) : 'OPERA Cloud not read yet'}</span>
          <button type="button" className="n-btn" disabled={!files.report || !!busy} onClick={refresh} title="Read the business date and the availability of every room type for the report's nights from OPERA Cloud (GETs only), save it, then compare. Nothing is sent.">
            Read back again
          </button>
        </div>
      </div>

      <section className="n-card" style={{ alignItems: 'stretch' }}>
        {inputs.map((i) => (
          <div key={i.key} className="n-row">
            <span style={{ fontWeight: 600, minWidth: 190 }}>{i.label}</span>
            <span className={files[i.key] ? 'mono' : 'n-dim'} style={{ overflowWrap: 'anywhere', flex: 1 }} title={files[i.key]}>
              {files[i.key] ? base(files[i.key]) : i.empty}
            </span>
            <button type="button" className="n-btn" disabled={!!busy} onClick={() => pick(i.key)}>
              Choose…
            </button>
            {files[i.key] && i.key !== 'report' && (
              <button type="button" className="n-btn" disabled={!!busy} onClick={() => setFiles((f) => ({ ...f, [i.key]: '' }))}>
                Clear
              </button>
            )}
          </div>
        ))}
        <div className="n-row">
          <button type="button" className="n-btn primary" disabled={!files.report || !!busy || (!files.extract && !!(files.roomTypes || files.roomStatus || files.blocks))} onClick={compare} title="Compare with the saved OPERA Cloud availability and reservations. No cloud call.">
            {busy || 'Compare'}
          </button>
          {a && (
            <span className="n-dim">
              Report {day(a.reportFirst)} – {day(a.reportLast)} · business date {day(a.businessDate)} ({a.dateSource === 'cloud' ? 'OPERA Cloud' : 'today, until a read back'}) · files in {base(a.out)}
            </span>
          )}
        </div>
        {!files.extract && (files.roomTypes || files.roomStatus || files.blocks) && <div className="n-msg err">Choose the future reservations extract: the other V5 reports explain the balance with it.</div>}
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
              {bal && <Tile label="Not explained" value={bal.notExplained} tone={bal.notExplained ? 'bad' : 'ok'} />}
            </div>
            {s.notRead > 0 && <p>{n(s.notRead)} room type nights were never read from OPERA Cloud, so they are not compared. Read back again to read them.</p>}
            {s.pastNights > 0 && <p>{n(s.pastNights)} nights of the report are before the business date and left out.</p>}
            {s.differ > 0 && !bal && <p>A difference is OPERA Cloud minus V5: + means OPERA Cloud has more rooms to sell. Choose the future reservations extract to see why each night differs.</p>}
          </section>

          {bal && <Causes bal={bal} cause={cause} onCause={setCause} onTracking={props.onTracking} />}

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
              <p className="n-dim">Each cell: V5 rooms available; where OPERA Cloud differs, its figure follows the arrow.{bal ? ' Click a red cell to see why.' : ''}</p>
              <Grid a={a} month={month} cell={cell} onCell={bal ? (c) => setCell(c) : undefined} />
              {cell && (
                <CellPanel cell={cell} b={selected} onClose={() => setCell(undefined)} />
              )}
            </section>
          )}

          {bal && (resvs.length > 0 || cell) && (
            <section className="n-card" style={{ alignItems: 'stretch' }} aria-label="Reservations behind the differences">
              <div className="n-row" style={{ justifyContent: 'space-between' }}>
                <h2>Reservations behind the differences{cell ? ': ' + cell.roomType + ' on ' + day(cell.night) : cause !== 'all' ? ': ' + causeLabel[cause] : ''}</h2>
                <div className="n-row">
                  {(cell || cause !== 'all') && (
                    <button type="button" className="n-btn" onClick={() => (setCell(undefined), setCause('all'))}>
                      Show all
                    </button>
                  )}
                  <button type="button" className="n-btn" onClick={props.onPost}>
                    Go to Step 5 Post
                  </button>
                </div>
              </div>
              {resvs.length === 0 ? (
                <p>No reservation changes this room type on this night.</p>
              ) : (
                <>
                  {resvs.length > shown && <p className="n-dim">The first {n(shown)} of {n(resvs.length)}; balance.csv in {base(a.out)} has them all.</p>}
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
            </section>
          )}

          {bal?.v5Check && <V5CheckCard c={bal.v5Check} known={bal.known} v5Date={bal.v5BusinessDate} />}

          {!bal && a.differences.length > 0 && (
            <section className="n-card" style={{ alignItems: 'stretch' }} aria-label="Differences">
              <h2>Differences</h2>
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

// Causes lists every cause with its room nights; a row filters the reservations below.
function Causes(props: { bal: Balance; cause: string; onCause: (c: string) => void; onTracking: () => void }) {
  const b = props.bal
  const missing: string[] = []
  if (!b.known.details) missing.push('OPERA Cloud figures behind its availability (read back again)')
  if (!b.known.roomTypes) missing.push('rooms per room type (Room Type report)')
  if (!b.known.outOfOrder) missing.push('out of order rooms (Room Status report)')
  if (!b.known.blocks) missing.push('block grids (V5 block files)')
  return (
    <section className="n-card" style={{ alignItems: 'stretch' }} aria-label="Why they differ">
      <h2>Why they differ</h2>
      <p>Every room night of difference under one cause: hotel-level causes first, then each reservation under its first problem. What is left is not explained and should be 0. Reservation tracking lists every problem of each reservation.</p>
      <div className="n-tablebox">
        <table className="n-table">
          <thead>
            <tr>
              <th>Cause</th>
              <th>Net (OPERA Cloud minus V5)</th>
              <th>Room nights</th>
              <th>Reservations</th>
              <th>What to do</th>
            </tr>
          </thead>
          <tbody>
            {b.causes.map((c) => (
              <tr key={c.cause} className={props.cause === c.cause ? 'sel' : ''} onClick={() => props.onCause(c.reservations ? c.cause : 'all')}>
                <td>{c.label}</td>
                <td className="mono">{signed(c.net)}</td>
                <td className="mono">{n(c.roomNights)}</td>
                <td className="mono">
                  {c.reservations ? (
                    <button type="button" className="n-linkbtn" onClick={() => props.onCause(c.cause)}>
                      {n(c.reservations)}
                    </button>
                  ) : (
                    '—'
                  )}
                </td>
                <td>{causeNext[c.cause]}</td>
              </tr>
            ))}
            <tr>
              <td>
                <strong>Not explained</strong>
              </td>
              <td />
              <td className="mono">
                <strong>{n(b.notExplained)}</strong>
              </td>
              <td />
              <td>{b.notExplained ? 'Nothing above explains these room nights' + (missing.length ? ': add ' + missing.join(', ') + '.' : '.') : 'Every difference has a cause.'}</td>
            </tr>
          </tbody>
        </table>
      </div>
      {b.blocks && b.blocks.length > 0 && (
        <details>
          <summary className="n-dim" style={{ cursor: 'pointer' }}>
            V5 blocks: {n(b.blocks.filter((x) => x.deducts).length)} take rooms from availability, {n(b.blocks.filter((x) => !x.deducts).length)} do not
          </summary>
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
                {b.blocks.map((x) => (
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
        </details>
      )}
      {b.blocks?.some((x) => !x.statusType) && <p className="n-dim">Some block statuses have no OPERA Cloud configuration in the hotel's cloud lists: use Load cloud lists on the Map step to read it (read-only); until then DEF and ACT deduct.</p>}
      {b.heldByBlock > 0 && <p>{n(b.heldByBlock)} reservations not posted are in a deducting block that still holds their room in OPERA Cloud: they change nothing.</p>}
      {b.notReadBack > 0 && (
        <p>
          {n(b.notReadBack)} posted reservations were not counted: their arrival dates were never read back. Read them back in{' '}
          <a href="#" onClick={(e) => (e.preventDefault(), props.onTracking())}>
            Reservation tracking
          </a>
          .
        </p>
      )}
    </section>
  )
}

function CellPanel(props: { cell: { roomType: string; night: string }; b?: CellBalance; onClose: () => void }) {
  const b = props.b
  return (
    <div className="n-card av-cell" style={{ alignItems: 'stretch' }}>
      <div className="n-row" style={{ justifyContent: 'space-between' }}>
        <strong>
          {props.cell.roomType} on {day(props.cell.night)}: {b ? signed(b.diff) : '0'} (OPERA Cloud minus V5)
        </strong>
        <button type="button" className="n-btn" onClick={props.onClose}>
          Close
        </button>
      </div>
      {!b ? (
        <p>No difference and no cause on this night.</p>
      ) : (
        <table className="n-table">
          <tbody>
            {Object.entries(b.causes).map(([c, d]) => (
              <tr key={c}>
                <td>{causeLabel[c] ?? c}</td>
                <td className="mono">{signed(d)}</td>
              </tr>
            ))}
            <tr>
              <td>Not explained</td>
              <td className="mono">{signed(b.notExplained)}</td>
            </tr>
          </tbody>
        </table>
      )}
    </div>
  )
}

function V5CheckCard(props: { c: NonNullable<Balance['v5Check']>; known: Balance['known']; v5Date: string }) {
  const c = props.c
  return (
    <section className="n-card" style={{ alignItems: 'stretch' }} aria-label="Does the extract explain the V5 report">
      <div className="n-row">
        <h2>Does the extract explain the V5 report?</h2>
        <Pill tone={c.remainder ? 'warn' : 'ok'}>{c.remainder ? n(c.remainder) + ' room nights not explained' : 'Yes'}</Pill>
      </div>
      <p>
        Per V5 room type and night: rooms − out of order (on {day(props.v5Date)} only, as the Room Status report prints it) − room nights sold in the extract
        {props.known.blocks ? ' − block rooms not picked up' : ''} should give the V5 figure. {n(c.explained)} of {n(c.cells)} room type nights do.
        {!props.known.blocks && ' Without the V5 block files, rooms held by blocks show as not explained.'} Guests already in house before the extract's first arrival are not in it either.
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
                <th>Not explained</th>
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
    </section>
  )
}

// Grid shows one month: a row per cloud room type, a column per night.
function Grid(props: { a: AvailOut; month: string; cell?: { roomType: string; night: string }; onCell?: (c: { roomType: string; night: string }) => void }) {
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
                const on = props.cell?.roomType === rt.code && props.cell?.night === x.night
                const title = day(x.night) + ' ' + rt.code + ': V5 ' + c.v5 + (c.oc === undefined ? ', OPERA Cloud not read' : ', OPERA Cloud ' + c.oc + (differs ? ' (' + signed(c.diff!) + ')' : ''))
                return (
                  <td
                    key={x.night}
                    className={'mono' + (differs ? ' av-diff' : c.oc === undefined ? ' av-unread' : '') + (on ? ' av-on' : '') + (props.onCell ? ' av-click' : '')}
                    title={title}
                    onClick={props.onCell ? () => props.onCell!({ roomType: rt.code, night: x.night }) : undefined}
                  >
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
