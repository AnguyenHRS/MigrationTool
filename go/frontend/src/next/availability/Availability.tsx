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
import { Hint, Part, Pill, Split } from '../parts'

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
  { key: 'extract', label: 'Future reservations', empty: 'Optional: the V5 extract (.xlsx or .csv) shows the cause of each difference' },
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

export default function Availability(props: { active: boolean; round: number; onMap: () => void; onTracking: () => void; onPost: () => void }) {
  const [files, setFiles] = useState<Files>({ report: '', extract: '', roomTypes: '', roomStatus: '', blocks: '' })
  const [loaded, setLoaded] = useState(false)
  const [a, setA] = useState<AvailOut>()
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
  // The extract is Reservation tracking's (one value for the hotel, phase 20o): read it again
  // each time the tab opens, before the compare below, so a file chosen there is used here.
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
  // A new round (a post ended, another folder, phase 20u) compares again when next shown, and
  // so does an extract changed in Reservation tracking (20o).
  const seenRound = useRef(props.round)
  const comparedExtract = useRef('')
  useEffect(() => {
    if (seenRound.current !== props.round) {
      seenRound.current = props.round
      ran.current = false
    }
    if (props.active && synced && !busy && files.report && (!ran.current || comparedExtract.current !== files.extract)) {
      ran.current = true
      comparedExtract.current = files.extract
      compare()
    }
  }, [props.active, synced, busy, files.report, files.extract, props.round])

  const pick = async (key: Input) => {
    try {
      const p = await App.OpenAvailabilityInput(key, files[key] || files.report)
      if (p) setFiles((f) => ({ ...f, [key]: p }))
    } catch (e) {
      setErr(errorText(e))
    }
  }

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

  // The V5 files, in the side bar (Split).
  const sideBar = (
    <>
      {inputs.map((i) => (
        <div key={i.key} className="n-side-file">
          <span className="n-side-label">{i.label}</span>
          <span className={files[i.key] ? 'mono' : 'n-dim'} title={files[i.key]}>
            {files[i.key] ? base(files[i.key]) : i.empty}
          </span>
          <div className="n-row">
            <button type="button" className="n-btn" disabled={!!busy} onClick={() => pick(i.key)}>
              Choose…
            </button>
            {files[i.key] && i.key !== 'report' && (
              <button type="button" className="n-btn" disabled={!!busy} onClick={() => setFiles((f) => ({ ...f, [i.key]: '' }))}>
                Clear
              </button>
            )}
          </div>
        </div>
      ))}
      <button type="button" className="n-btn primary" disabled={!files.report || !!busy || (!files.extract && !!(files.roomTypes || files.roomStatus || files.blocks))} onClick={compare} title="Compare with the saved OPERA Cloud availability and reservations. No cloud call.">
        {busy || 'Compare'}
      </button>
      {a && (
        <div className="n-dim n-side-meta">
          <span>Report {day(a.reportFirst)} – {day(a.reportLast)}</span>
          <span title={a.dateSource === 'cloud' ? 'From OPERA Cloud at the last read back' : 'Today, until a read back gives OPERA Cloud\'s'}>Business date {day(a.businessDate)}</span>
          <span title={a.out}>Files in {base(a.out)}</span>
        </div>
      )}
      {!files.extract && (files.roomTypes || files.roomStatus || files.blocks) && <div className="n-msg err">Choose the future reservations extract: the other V5 reports explain the balance with it.</div>}
      {err && <div className="n-msg err">{err}</div>}
      {busy && lines.length > 0 && <div className="n-dim mono">{lines[lines.length - 1]}</div>}
    </>
  )

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <div className="n-row" style={{ justifyContent: 'space-between', alignItems: 'flex-start' }}>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 6, maxWidth: 720 }}>
          <h1>Availability balance<Hint text="Rooms still available per room type and night: the V5 availability report next to OPERA Cloud, and why each night differs. Overbooking counts on both sides, so it has to match too." /></h1>
        </div>
        <div className="n-row">
          <span className="n-dim">{lastRead ? 'OPERA Cloud read ' + readTime(lastRead.readAt) : 'OPERA Cloud not read yet'}</span>
          <button type="button" className="n-btn" disabled={!files.report || !!busy} onClick={refresh} title="Read the business date and the availability of every room type for the report's nights from OPERA Cloud (GETs only), save it, then compare. Nothing is sent.">
            Read back again
          </button>
        </div>
      </div>

      <Split id="availability" title="V5 files" hint="The V5 availability report is required. The future reservations extract shows the cause of each difference; the Room Type and Room Status reports and the V5 block files add the hotel causes. The files are remembered for this hotel." side={sideBar}>
        {!a && !busy && (
          <section className="n-card">
            <p className="n-dim">Choose the V5 availability report in V5 files, then Compare.</p>
          </section>
        )}
        {a && s && (
          <>
            <Part
              id="av-result"
              title={s.nights ? 'Nights ' + day(a.from) + ' – ' + day(a.to) : 'No night to compare'}
              hint="Max. Available Rooms (OPERA Cloud) against Rooms Available (V5 availability report), per room type and night. A difference is OPERA Cloud minus V5: + means OPERA Cloud has more rooms to sell. Nights never read from OPERA Cloud are not compared: Read back again to read them. Nights before the business date are left out. Choose the future reservations extract to see why each night differs."
              summary={<Pill tone={tone}>{tone === 'ok' ? 'V5 and OPERA Cloud match' : tone === 'bad' ? 'Differences' : tone === 'warn' ? 'Not read back' : 'Not compared'}</Pill>}
            >
              <div className="n-tiles">
                <Tile label="Nights compared" value={s.nights} hint="Nights of the V5 report from OPERA Cloud's business date on. Earlier nights are left out." />
                <Tile label="Room types" value={s.roomTypes} hint="OPERA Cloud room types compared. Each V5 room type is counted under its cloud room type through the room type mapping." />
                <Tile label="Matching room type nights" value={s.same} tone={s.same ? 'ok' : undefined} hint="Room type and night where V5 Rooms Available equals OPERA Cloud Max. Available Rooms." />
                <Tile label="Differing room type nights" value={s.differ} tone={s.differ ? 'bad' : undefined} hint="Room type and night where V5 Rooms Available and OPERA Cloud Max. Available Rooms are not equal." />
                <Tile label="Room nights of difference" value={s.difference} tone={s.difference ? 'bad' : undefined} hint="OPERA Cloud Max. Available Rooms minus V5 Rooms Available, added up over every room type and night without the sign: 2 more in one night and 1 fewer in another make 3." />
                <Tile label="Not read from OPERA Cloud" value={s.notRead} tone={s.notRead ? 'warn' : undefined} hint="Room type nights with no OPERA Cloud availability saved yet, so not compared. Read back again." />
                {bal && <Tile label="Room nights with cause not defined" value={bal.notExplained} tone={bal.notExplained ? 'bad' : 'ok'} hint="Room nights of difference that none of the causes in Why they differ accounts for. Should be 0." />}
              </div>
              {s.pastNights > 0 && <p className="n-dim">{n(s.pastNights)} past nights left out</p>}
            </Part>

            {a.nights.length > 0 && (
              <Part
                id="av-nights"
                title="Per night"
                hint={'Laid out like Property Availability in OPERA Cloud. Each cell: V5 Rooms Available; where OPERA Cloud Max. Available Rooms differs, it follows the arrow. Open a room type (+) for both figures and the difference.' + (bal ? ' Click a cell to see why it differs.' : '')}
                summary={s && s.differ > 0 ? n(s.differ) + ' room type nights differ' : s ? 'No difference' : undefined}
              >
                <Grid key={a.out} a={a} cell={cell} onCell={bal ? (c) => setCell(c) : undefined} />
                {cell && <CellPanel cell={cell} b={selected} onClose={() => setCell(undefined)} />}
              </Part>
            )}

            {bal && <Causes bal={bal} cause={cause} onCause={setCause} onTracking={props.onTracking} />}

            {a.unmapped.length > 0 && (
              <Part
                id="av-unmapped"
                title="V5 room types without a cloud room type"
                hint="Their rooms are in no column below. Map them, then compare again."
                summary={n(a.unmapped.length)}
                actions={
                  <button type="button" className="n-btn" onClick={props.onMap}>
                    Go to Step 3 Map
                  </button>
                }
              >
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
              </Part>
            )}

            {a.roomTypes.length > 0 && (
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
              </Part>
            )}


            {bal && (resvs.length > 0 || cell) && (
              <Part
                id="av-resvs"
                title={'Reservations behind the differences' + (cell ? ': ' + cell.roomType + ' on ' + day(cell.night) : cause !== 'all' ? ': ' + causeLabel[cause] : '')}
                summary={n(resvs.length)}
                actions={
                  <>
                    {(cell || cause !== 'all') && (
                      <button type="button" className="n-btn" onClick={() => (setCell(undefined), setCause('all'))}>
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
              </Part>
            )}

            {bal?.v5Check && <V5CheckCard c={bal.v5Check} known={bal.known} v5Date={bal.v5BusinessDate} />}

            {!bal && a.differences.length > 0 && (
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
          </>
        )}
      </Split>
    </div>
  )
}

function Tile(props: { label: string; value: number; tone?: 'ok' | 'warn' | 'bad'; hint?: string }) {
  return (
    <div className={'n-tile' + (props.tone ? ' ' + props.tone : '')}>
      <span className="n-tile-n mono">{n(props.value)}</span>
      <span>
        {props.label}
        {props.hint && <Hint text={props.hint} />}
      </span>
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
    <Part
      id="av-causes"
      title="Why they differ"
      hint="Every room night of difference under one cause: hotel-level causes first, then each reservation under its first problem. What is left is Cause not defined and should be 0. Reservation tracking lists every problem of each reservation. Reservations not posted that are in a deducting block still holding their room change nothing; posted reservations whose arrival dates were never read back are not counted."
      summary={'Cause not defined: ' + n(b.notExplained)}
    >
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
                <strong>Cause not defined</strong>
              </td>
              <td />
              <td className="mono">
                <strong>{n(b.notExplained)}</strong>
              </td>
              <td />
              <td>{b.notExplained ? 'None of the causes above accounts for these room nights' + (missing.length ? ': add ' + missing.join(', ') + '.' : '.') : 'Every difference has a cause.'}</td>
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
      {b.blocks?.some((x) => !x.statusType) && (
        <p className="n-dim">
          Block statuses not configured
          <Hint text="Some block statuses have no OPERA Cloud configuration in the hotel's cloud lists: use Load cloud lists on the Map step to read it (read-only); until then DEF and ACT deduct." />
        </p>
      )}
      {b.heldByBlock > 0 && <p className="n-dim">{n(b.heldByBlock)} not posted, held by their block</p>}
      {b.notReadBack > 0 && (
        <p>
          {n(b.notReadBack)} posted, not read back:{' '}
          <a href="#" onClick={(e) => (e.preventDefault(), props.onTracking())}>
            Reservation tracking
          </a>
        </p>
      )}
    </Part>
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
              <td>Cause not defined</td>
              <td className="mono">{signed(b.notExplained)}</td>
            </tr>
          </tbody>
        </table>
      )}
    </div>
  )
}

// extractGap says how the extract and the V5 report differ: a negative remainder is a booking V5
// counts that the extract does not have, a positive one a booking only the extract has.
function extractGap(rows: V5CheckRow[]): string {
  const missing = rows.reduce((t, r) => t + (r.remainder < 0 ? -r.remainder : 0), 0)
  const more = rows.reduce((t, r) => t + (r.remainder > 0 ? r.remainder : 0), 0)
  const parts: string[] = []
  if (missing) parts.push(n(missing) + ' room night' + (missing === 1 ? '' : 's') + ' not found in the extract file')
  if (more) parts.push(n(more) + ' more in the extract file than in the V5 report')
  return parts.join(' · ')
}

function V5CheckCard(props: { c: NonNullable<Balance['v5Check']>; known: Balance['known']; v5Date: string }) {
  const c = props.c
  return (
    <Part
      id="av-v5check"
      title="Is every V5 booking in the extract file?"
      hint={'Per V5 room type and night: rooms − out of order (on ' +
              day(props.v5Date) +
              ' only, as the Room Status report prints it) − room nights sold in the extract' +
              (props.known.blocks ? ' − block rooms not picked up' : '') +
              ' should give the V5 figure.' +
              (props.known.blocks ? '' : ' Without the V5 block files, rooms held by blocks are not found in the extract file.') +
              " Guests already in house before the extract's first arrival are not in it either."}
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

// Grid is the Per night view in the layout of OPERA Cloud's Property Availability: a column per
// night (date and weekday, weekends shaded), the House total first, then a row per cloud room
// type that opens (+) into its V5, OPERA Cloud and Difference rows. Days and the arrows move the
// window of nights. A cell shows V5's rooms available, and OPERA Cloud's after the arrow where
// they differ; a click opens why (with the extract).
type Pick = { roomType: string; night: string }
const weekdays = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']
function weekday(night: string): number {
  return new Date(night + 'T00:00:00').getDay()
}

function Grid(props: { a: AvailOut; cell?: Pick; onCell?: (c: Pick) => void }) {
  const all = props.a.nights
  const [days, setDays] = useState(14)
  const [start, setStart] = useState(() => Math.max(0, all.findIndex((x) => x.cells.some((c) => c.diff !== undefined && c.diff !== 0))))
  const [open, setOpen] = useState<Set<string>>(new Set())
  const from = Math.min(start, Math.max(0, all.length - days))
  const nights = all.slice(from, from + days)
  const codes = ['HOUSE', ...props.a.roomTypes.map((r) => r.code)]
  const allOpen = codes.every((c) => open.has(c))
  const toggle = (code: string) =>
    setOpen((o) => {
      const next = new Set(o)
      if (next.has(code)) next.delete(code)
      else next.add(code)
      return next
    })
  const jump = (date: string) => {
    const i = all.findIndex((x) => x.night >= date)
    setStart(i < 0 ? all.length - 1 : i)
  }
  if (nights.length === 0) return null

  // House: every room type added up; OPERA Cloud only where every room type was read.
  const house = nights.map((x) => {
    const v5 = x.cells.reduce((t, c) => t + c.v5, 0)
    const read = x.cells.every((c) => c.oc !== undefined)
    const oc = read ? x.cells.reduce((t, c) => t + (c.oc ?? 0), 0) : undefined
    return { v5, oc, diff: oc === undefined ? undefined : oc - v5 }
  })
  const head = (
    <tr>
      <th className="oc-name" colSpan={3} />
      {nights.map((x) => {
        const wd = weekday(x.night)
        return (
          <th key={x.night} className={wd === 0 || wd === 6 ? 'oc-wkend' : undefined} title={day(x.night)}>
            {x.night.slice(8, 10) + '.' + x.night.slice(5, 7)}
            <small>{weekdays[wd]}</small>
          </th>
        )
      })}
    </tr>
  )
  const valueCells = (code: string, vals: { v5: number; oc?: number; diff?: number }[], clickable: boolean) =>
    nights.map((x, k) => {
      const c = vals[k]
      const differs = c.diff !== undefined && c.diff !== 0
      const wd = weekday(x.night)
      const on = props.cell?.roomType === code && props.cell?.night === x.night
      const click = clickable && props.onCell
      const title = day(x.night) + ' ' + code + ': V5 ' + c.v5 + (c.oc === undefined ? ', OPERA Cloud not read' : ', OPERA Cloud ' + c.oc + (differs ? ' (' + signed(c.diff!) + ')' : ''))
      return (
        <td
          key={x.night}
          className={
            'mono oc-val' +
            (wd === 0 || wd === 6 ? ' oc-wkend' : '') +
            (differs ? ' av-diff' : c.oc === undefined ? ' av-unread' : '') +
            (c.v5 < 0 && !differs ? ' oc-neg' : '') +
            (on ? ' av-on' : '') +
            (click ? ' av-click' : '')
          }
          title={title}
          onClick={click ? () => props.onCell!({ roomType: code, night: x.night }) : undefined}
        >
          {c.v5}
          {differs ? '→' + c.oc : ''}
        </td>
      )
    })
  const subRows = (code: string, vals: { v5: number; oc?: number; diff?: number }[]) =>
    (
      [
        ['V5 Rooms Available', (c: (typeof vals)[number]) => String(c.v5)],
        ['OPERA Cloud Max. Available Rooms', (c: (typeof vals)[number]) => (c.oc === undefined ? '—' : String(c.oc))],
        ['Difference (OPERA Cloud − V5)', (c: (typeof vals)[number]) => (c.diff === undefined ? '—' : signed(c.diff))],
      ] as const
    ).map(([label, f]) => (
      <tr key={code + label} className="oc-sub">
        <th className="oc-name" />
        <th className="oc-name" />
        <th className="oc-label">{label}</th>
        {nights.map((x, k) => {
          const wd = weekday(x.night)
          const c = vals[k]
          return (
            <td key={x.night} className={'mono' + (wd === 0 || wd === 6 ? ' oc-wkend' : '') + (label.startsWith('Difference') && c.diff ? ' oc-neg' : '')}>
              {f(c)}
            </td>
          )
        })}
      </tr>
    ))
  const row = (code: string, name: string, vals: { v5: number; oc?: number; diff?: number }[], clickable: boolean, cls?: string) => [
    <tr key={code} className={cls}>
      <th className="oc-name">
        <button type="button" className="oc-exp" aria-expanded={open.has(code)} aria-label={(open.has(code) ? 'Close ' : 'Open ') + name} onClick={() => toggle(code)}>
          {open.has(code) ? '−' : '+'}
        </button>
      </th>
      <th className="oc-name mono">{name}</th>
      <th className="oc-label" title="V5 Rooms Available; where OPERA Cloud Max. Available Rooms differs, it follows the arrow">Available Rooms</th>
      {valueCells(code, vals, clickable)}
    </tr>,
    ...(open.has(code) ? subRows(code, vals) : []),
  ]

  return (
    <>
      <div className="n-ocbar">
        <button type="button" className="n-btn" onClick={() => setOpen(allOpen ? new Set() : new Set(codes))} title="Show the V5, OPERA Cloud and Difference rows of every room type">
          {allOpen ? '− Collapse all' : '+ Expand all'}
        </button>
        <label className="n-row" title="First night shown">
          <span className="n-dim">From</span>
          <input type="date" value={nights[0].night} min={all[0].night} max={all[all.length - 1].night} onChange={(e) => e.target.value && jump(e.target.value)} />
        </label>
        <label className="n-row">
          <span className="n-dim">Days</span>
          <select value={days} onChange={(e) => setDays(Number(e.target.value))}>
            {[7, 14, 21, 28].map((d) => (
              <option key={d} value={d}>
                {d}
              </option>
            ))}
          </select>
        </label>
        <button type="button" className="n-btn" aria-label="Earlier nights" disabled={from === 0} onClick={() => setStart(Math.max(0, from - days))}>
          ◀
        </button>
        <button type="button" className="n-btn" aria-label="Later nights" disabled={from + days >= all.length} onClick={() => setStart(from + days)}>
          ▶
        </button>
      </div>
      <div className="n-tablebox">
        <table className="n-ocgrid">
          <thead>{head}</thead>
          <tbody>
            {row('HOUSE', 'House', house, false, 'oc-house')}
            {props.a.roomTypes.map((rt, i) =>
              row(
                rt.code,
                rt.code,
                nights.map((x) => x.cells[i]),
                true,
              ),
            )}
          </tbody>
        </table>
      </div>
    </>
  )
}
