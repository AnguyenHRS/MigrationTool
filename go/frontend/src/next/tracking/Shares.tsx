// Shares reservation (phase 37i; a sub tab of Reservation tracking, user 2026-11-25): each V5 share as one group, its main leg and how many of the other
// legs are joined to it in OPERA Cloud, with the reason and the next step for every leg that is
// not. It runs the same offline comparison as Reservation tracking (`monitor reservations`, no
// cloud call) on the hotel's one extract and the saved read-back, so it has no Refresh of its
// own: Reservation tracking reads OPERA Cloud again. A main leg still missing legs shows only
// here; Reservation tracking's Need attention and the Verify gate do not count it.
import { Fragment, useEffect, useRef, useState } from 'react'
import { App, errorText, failure, output } from '../../api'
import { Hint, Pill } from '../parts'
import { day, linkLabel, type Link } from './Tracking'

type State = 'notPosted' | 'combineNotDone' | 'joinBroken' | 'otherMain' | 'joined' | 'mainUnknown'

interface Leg {
  v5: string
  oc?: string
  state: State
  reason?: string
  next?: string
  link?: Link
}
interface Group {
  mainV5?: string
  mainOc?: string
  arrival: string
  expected: number
  joined: number
  complete: boolean
  legs: Leg[]
  cloudShared: number
  cloudNote?: string
  reason?: string
}
interface SharesOut {
  summary: { shares: { groups: number; complete: number; incomplete: number; legsMissing: number } }
  shares: Group[]
}

const stateText: Record<State, string> = {
  notPosted: 'Not posted',
  combineNotDone: 'Not joined yet',
  joinBroken: 'Join broken',
  otherMain: 'Joined to another main',
  joined: 'Joined',
  mainUnknown: 'Main not known',
}
const stateTone: Record<State, 'ok' | 'warn' | 'bad' | 'idle'> = {
  notPosted: 'bad',
  combineNotDone: 'warn',
  joinBroken: 'bad',
  otherMain: 'bad',
  joined: 'ok',
  mainUnknown: 'warn',
}
const n = (x: number) => x.toLocaleString('en-US')
const groupKey = (g: Group) => (g.mainV5 ?? '') + '|' + g.legs.map((l) => l.v5).join(',')

function title(g: Group): string {
  const main = g.mainV5 ? 'Main ' + g.mainV5 + (g.mainOc ? ' (OC ' + g.mainOc + ')' : ' (not in OPERA Cloud)') : 'Main not known'
  return main + ': ' + g.joined + ' of ' + g.expected + ' leg' + (g.expected === 1 ? '' : 's') + ' joined'
}

export default function Shares(props: { active: boolean; round: number; onGo: (link: Link) => void; onTracking: () => void }) {
  const [extract, setExtract] = useState<string>()
  const [out, setOut] = useState<SharesOut>()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [all, setAll] = useState(false)
  const [text, setText] = useState('')
  const [open, setOpen] = useState('')

  const compare = async (file: string) => {
    setBusy(true)
    setErr('')
    try {
      const r = await App.Tracking(file, '')
      const stop = failure(r)
      if (stop) setErr(stop)
      else setOut(output<SharesOut>(r))
    } catch (e) {
      setErr(errorText(e))
    }
    setBusy(false)
  }
  // The extract is the hotel's one extract, chosen in Reservation tracking: read it each time
  // the tab opens, and compare once per extract and round (a post ended, another folder).
  const ranFor = useRef('')
  useEffect(() => {
    if (!props.active) return
    App.TrackingFiles()
      .then(([e]) => {
        const file = e ?? ''
        setExtract(file)
        const key = file + '|' + props.round
        if (file && ranFor.current !== key) {
          ranFor.current = key
          compare(file)
        }
      })
      .catch((e) => setErr(errorText(e)))
  }, [props.active, props.round])

  const s = out?.summary.shares
  const groups = (out?.shares ?? []).filter((g) => {
    if (!all && g.complete) return false
    if (!text) return true
    const ids = [g.mainV5, g.mainOc, ...g.legs.flatMap((l) => [l.v5, l.oc])]
    return ids.some((id) => id && id.includes(text.trim()))
  })
  const tone = !s ? 'idle' : s.incomplete ? 'bad' : 'ok'

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <h1>
        Shares reservation
        <Hint text="Each V5 share with its main leg (the one the others join in OPERA Cloud) and how many of its other legs are joined. It reads the extract and the last read-back of Future reservations, offline: Refresh from OPERA Cloud there reads OPERA Cloud again. A main leg still missing legs shows only here. This screen never changes OPERA Cloud." />
      </h1>

      <section className={'av-card av-banner ' + tone} aria-live="polite">
        {extract === '' && (
          <div className="n-row">
            <span>Choose the V5 future reservations extract in Future reservations first.</span>
            <button type="button" className="n-btn primary" onClick={props.onTracking}>
              Go to Future reservations
            </button>
          </div>
        )}
        {busy && (
          <div className="n-row">
            <Pill tone="idle">Comparing…</Pill>
          </div>
        )}
        {err && !busy && (
          <div className="n-row">
            <span>{err}</span>
            {extract && (
              <button type="button" className="n-btn" onClick={() => compare(extract)}>
                Compare again
              </button>
            )}
          </div>
        )}
        {s && !busy && (
          <h2 style={{ margin: 0 }}>
            {n(s.groups)} share{s.groups === 1 ? '' : 's'} · {n(s.complete)} complete
            {s.incomplete > 0 && (
              <>
                {' '}
                · {n(s.incomplete)} main leg{s.incomplete === 1 ? '' : 's'} missing {n(s.legsMissing)} leg{s.legsMissing === 1 ? '' : 's'}
              </>
            )}
          </h2>
        )}
      </section>

      {s && (
        <section className="n-card" aria-label="Shares">
          <div className="n-row" style={{ flexWrap: 'wrap', gap: 12 }}>
            <label>
              Show{' '}
              <select value={all ? 'all' : 'incomplete'} onChange={(e) => (setAll(e.target.value === 'all'), setOpen(''))}>
                <option value="incomplete">Incomplete ({n(s.incomplete)})</option>
                <option value="all">All ({n(s.groups)})</option>
              </select>
            </label>
            <label>
              V5 or OPERA Cloud ID{' '}
              <input type="search" value={text} title="Shares where a leg's V5 or OPERA Cloud ID contains this text" onChange={(e) => setText(e.target.value)} />
            </label>
            <span className="n-dim">
              Showing {n(groups.length)} of {n(s.groups)}
            </span>
          </div>
          {groups.length === 0 ? (
            <p>{s.groups === 0 ? 'No shares in the extract.' : all || text ? 'Nothing here.' : 'Every share is complete.'}</p>
          ) : (
            <div className="n-tablebox">
              <table className="n-table">
                <thead>
                  <tr>
                    <th>Share</th>
                    <th>Arrival</th>
                    <th>Legs</th>
                  </tr>
                </thead>
                <tbody>
                  {groups.map((g) => {
                    const k = groupKey(g)
                    const isOpen = open === k
                    const toggle = () => setOpen(isOpen ? '' : k)
                    return (
                      <Fragment key={k}>
                        <tr className={isOpen ? 'sel' : ''} onClick={toggle} style={{ cursor: 'pointer' }}>
                          <td>
                            <button
                              type="button"
                              className="n-linkbtn"
                              aria-expanded={isOpen}
                              onClick={(e) => {
                                e.stopPropagation()
                                toggle()
                              }}
                            >
                              {title(g)}
                            </button>
                            {g.reason && <div style={{ fontSize: 13, color: 'var(--n-text-2)' }}>{g.reason}</div>}
                          </td>
                          <td style={{ whiteSpace: 'nowrap' }}>{g.arrival ? day(g.arrival) : '—'}</td>
                          <td>{g.complete ? <Pill tone="ok">Complete</Pill> : <Pill tone="bad">{n(g.expected - g.joined)} missing</Pill>}</td>
                        </tr>
                        {isOpen && (
                          <tr>
                            <td colSpan={3}>
                              <Legs g={g} onGo={props.onGo} />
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
    </div>
  )
}

function Legs(props: { g: Group; onGo: (l: Link) => void }) {
  const g = props.g
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 10, padding: '4px 0 8px' }}>
      {g.cloudNote && <div className="n-msg">{g.cloudNote}</div>}
      <table className="n-table">
        <thead>
          <tr>
            <th>Leg V5</th>
            <th>OPERA Cloud</th>
            <th>State</th>
            <th>Reason and next step</th>
          </tr>
        </thead>
        <tbody>
          {g.legs.map((l) => (
            <tr key={l.v5}>
              <td className="mono">{l.v5}</td>
              <td className="mono n-dim">{l.oc || '—'}</td>
              <td>
                <Pill tone={stateTone[l.state]}>{stateText[l.state]}</Pill>
              </td>
              <td>
                {l.reason && <div>{l.reason}</div>}
                {l.next && <div style={{ fontSize: 13, color: 'var(--n-text-2)' }}>{l.next}</div>}
                {l.link && l.link !== 'cloud' && (
                  <button type="button" className="n-btn" style={{ marginTop: 4 }} onClick={() => props.onGo(l.link!)}>
                    {linkLabel[l.link]}
                  </button>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
