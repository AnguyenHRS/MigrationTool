// Small parts of the new layout (phase 20a): status pill, hotel bar, step bar.
import { createContext, useContext, useEffect, useState } from 'react'
import type { ui } from '../wailsjs/go/models'
import { App } from '../api'

export type Tone = 'ok' | 'warn' | 'bad' | 'idle'

// Pill is a status pill: green ok, amber warn, red bad, grey idle (not started).
export function Pill(props: { tone: Tone; children: React.ReactNode }) {
  return <span className={'n-pill ' + props.tone}>{props.children}</span>
}

// The OHIP credentials are not a tab (phase 23g): they open from Edit on a hotel's card and on
// the Step 1 Connect card.
export type HotelTab = 'migration' | 'tracking' | 'availability' | 'post' | 'settings'
export const hotelTabs: { id: HotelTab; label: string }[] = [
  { id: 'migration', label: 'Migration' },
  { id: 'tracking', label: 'Reservation tracking' },
  { id: 'availability', label: 'Availability balance' },
  { id: 'post', label: 'Post migration' },
  { id: 'settings', label: 'Settings' },
]

// HotelBar shows the hotel being worked on (its folder, <HotelID>-UAT or -PRD), its tabs and
// the way back to Home.
// locked (phase 20y): the reason the tabs and Switch hotel cannot be used now (a task runs).
// tabsLocked (phase 30c): the reason the tabs but the guided migration cannot be used (no valid
// licence); Switch hotel stays, so another hotel can be picked.
export function HotelBar(props: {
  hotel: ui.HotelCard
  tab: HotelTab
  onTab: (t: HotelTab) => void
  onSwitch: () => void
  help?: Record<HotelTab, string>
  locked?: string
  tabsLocked?: string
}) {
  return (
    <nav className="n-hotel" aria-label="Hotel">
      <div className="n-hotel-id">
        <span className="n-hotel-code" aria-hidden="true">
          {props.hotel.hotelId.slice(0, 3)}
        </span>
        <span style={{ fontWeight: 600, fontSize: 15 }}>{'Hotel ' + props.hotel.key}</span>
        <button type="button" className="n-btn" onClick={props.onSwitch} disabled={!!props.locked} title={props.locked || 'Back to the list of hotels'}>
          Switch hotel
        </button>
      </div>
      <div className="n-tabs">
        {hotelTabs.map((t) => (
          <button
            key={t.id}
            type="button"
            className="n-tab"
            aria-current={props.tab === t.id ? 'page' : undefined}
            onClick={() => props.onTab(t.id)}
            disabled={props.tab !== t.id && (!!props.locked || (!!props.tabsLocked && t.id !== 'migration'))}
            title={(props.tab !== t.id && (props.locked || (t.id !== 'migration' && props.tabsLocked))) || props.help?.[t.id]}
          >
            {t.label}
          </button>
        ))}
      </div>
    </nav>
  )
}

export interface Step {
  label: string
  note: React.ReactNode
  done: boolean // the step is really finished (a clean test, check or dry run), not just passed
  help?: string // hover text of the step button
}

// StepBar is the guided migration's step bar: numbered steps, a check mark on the ones that are
// done (user decision after 20c: a step passed but not done keeps its number, so the tick never
// contradicts its status pill), the current one outlined.
// A blocked step (phase 20y: an earlier step is not complete, or a task runs) is grey, with the
// reason as its hover text.
export function StepBar(props: { steps: Step[]; current: number; onPick: (i: number) => void; blocked?: (i: number) => string }) {
  return (
    <nav className="n-steps" aria-label="Migration steps">
      <ol>
        {props.steps.map((s, i) => {
          const done = s.done
          const why = i === props.current ? '' : (props.blocked?.(i) ?? '')
          return (
            <li key={s.label}>
              <button
                type="button"
                className={'n-step' + (done ? ' done' : '') + (why ? ' locked' : '')}
                aria-current={i === props.current ? 'step' : undefined}
                onClick={() => props.onPick(i)}
                disabled={!!why}
                title={why || s.help}
              >
                <span className="n-dot" aria-hidden="true">
                  {done ? '✓' : i + 1}
                </span>
                <span className="n-step-text">
                  <span className="n-step-label">{s.label}</span>
                  {s.note}
                </span>
              </button>
            </li>
          )
        })}
      </ol>
    </nav>
  )
}

// Hint is a small ⓘ next to a heading or a value: the explanation shows on hover (and to
// screen readers), so the screens keep only short text (user, 2026-11-09).
// StoreNotice says why the live posts of this screen are closed by the job store (phase 32n): the
// same problems close the main post, and their ways out (Restore, Start new, Use this store, Post
// from here anyway) are on Post migration, Step 5. It reads the store again whenever recheck
// changes (a task ends).
export function StoreNotice(props: { active: boolean; recheck?: unknown }) {
  const [s, setS] = useState<ui.StoreState>()
  useEffect(() => {
    if (!props.active) return
    App.StoreProblem()
      .then(setS)
      .catch(() => setS(undefined))
  }, [props.active, props.recheck])
  if (!s?.store) return null
  return (
    <div className="n-msg err" role="alert">
      {s.reason} Posts are closed until this is put right in Migration › Step 5 Post{s.backup ? ' (newest backup: ' + s.backup + ')' : ''}.
    </div>
  )
}

// whyOff is the hover text of a button that may be disabled: the first reason that holds, so a
// greyed button always says why (UI review 2026-12-11); '' when none holds.
export function whyOff(reasons: [unknown, string][]): string {
  return reasons.find(([on]) => !!on)?.[1] ?? ''
}

export function Hint(props: { text: string }) {
  return (
    <span className="n-hint" title={props.text} aria-label={props.text} role="img" tabIndex={0}>
      ⓘ
    </span>
  )
}

export interface StepLink {
  label: string
  title: string // hover text; for a disabled Next, the reason it is blocked
  onClick: () => void
  disabled?: boolean
  primary?: boolean // Next is primary unless said otherwise
  step?: number // the step it opens (0-5): greyed while that step is blocked (phase 20y)
}

// StepNav (phase 20y) tells the steps' Back and Next whether the step they open is blocked,
// and why ('' when it may open). The shell provides it; outside it nothing is blocked.
export const StepNav = createContext<{ blocked: (i: number) => string }>({ blocked: () => '' })

// StepHead is the top row of a migration step (phase 20s): the title, and beside it the note
// (problems left, failed, still to post), Back and Next. They sit at the top so they are seen
// without scrolling, and always lead to the neighbouring step; buttons that belong to a
// situation stay on their card.
export function StepHead(props: { title: React.ReactNode; hint?: string; note?: React.ReactNode; back?: StepLink; next?: StepLink }) {
  const nav = useContext(StepNav)
  const gate = (l?: StepLink): StepLink | undefined => {
    const why = l && l.step !== undefined ? nav.blocked(l.step) : ''
    return l && why ? { ...l, disabled: true, title: why } : l
  }
  const back = gate(props.back)
  const next = gate(props.next)
  return (
    <div className="n-head">
      <h1>
        {props.title}
        {props.hint && <Hint text={props.hint} />}
      </h1>
      {(props.note || back || next) && (
        <div className="n-row">
          {props.note && <span className="n-dim">{props.note}</span>}
          {back && (
            <button type="button" className="n-btn" onClick={back.onClick} disabled={back.disabled} title={back.title}>
              {back.label}
            </button>
          )}
          {next && (
            <button type="button" className={'n-btn' + (next.primary === false ? '' : ' primary')} onClick={next.onClick} disabled={next.disabled} title={next.title}>
              {next.label}
            </button>
          )}
        </div>
      )}
    </div>
  )
}

// Disclose is a closed block at the bottom of a step (phases 20l–20s, rule 4): Details or
// More options. Its content is mounted only when open, so a closed block reads nothing. Open
// and onToggle let a screen keep the state itself (e.g. to open it from a link).
export function Disclose(props: { label: string; title?: string; open?: boolean; onToggle?: (open: boolean) => void; children: React.ReactNode }) {
  const [own, setOwn] = useState(false)
  const open = props.open ?? own
  const toggle = () => (props.onToggle ? props.onToggle(!open) : setOwn(!open))
  return (
    <section className="n-card n-more">
      <button type="button" className="n-disclose" aria-expanded={open} onClick={toggle} title={props.title}>
        <span>{props.label}</span>
        <span aria-hidden="true">{open ? '−' : '+'}</span>
      </button>
      {open && <div className="n-old n-details">{props.children}</div>}
    </section>
  )
}

export interface AttentionItem {
  key: string
  fix: React.ReactNode // what to do, shown first
  detail?: React.ReactNode // the reason or the examples, under the fix
}

// Attention is the Needs attention list (phases 20l–20s, rule 3): what the user has to do,
// the fix first and the reason under it. Nothing is drawn when the list is empty.
export function Attention(props: { items: AttentionItem[]; count?: number }) {
  if (props.items.length === 0) return null
  return (
    <section className="n-card">
      <h2>Needs attention ({props.count ?? props.items.length})</h2>
      <ul className="n-attn">
        {props.items.map((i) => (
          <li key={i.key}>
            <div>{i.fix}</div>
            {i.detail && <div className="n-dim">{i.detail}</div>}
          </li>
        ))}
      </ul>
    </section>
  )
}

// useStored is an on/off choice kept on this computer (a part's or a side bar's state); it
// still works when the browser storage is not available.
export function useStored(key: string, def: boolean): [boolean, (v: boolean) => void] {
  const [v, setV] = useState(() => {
    try {
      const x = localStorage.getItem(key)
      return x === null ? def : x === '1'
    } catch {
      return def
    }
  })
  const set = (nv: boolean) => {
    setV(nv)
    try {
      localStorage.setItem(key, nv ? '1' : '0')
    } catch {
      // not remembered
    }
  }
  return [v, set]
}

// Part is a card that minimizes to one line (its title, a summary and its actions), expands
// again, or fills the window (⛶; Esc or the button goes back) (user, 2026-11-09). Open or
// minimized is kept per part on this computer, unless the screen keeps it (open and onToggle,
// phase 20p: parts under a Details that start closed and open from a link).
// desc is one line under the title, the header is then clickable over its whole width; keep hides
// the closed content instead of removing it, so an open edit or a running import is not lost;
// noFull leaves the full-screen button out (the Settings cards, user 2026-12-12).
export function Part(props: {
  id: string
  title: React.ReactNode
  hint?: string
  summary?: React.ReactNode
  actions?: React.ReactNode
  open?: boolean
  onToggle?: (open: boolean) => void
  desc?: string
  keep?: boolean
  noFull?: boolean
  children: React.ReactNode
}) {
  const [stored, setStored] = useStored('n-part:' + props.id, true)
  const open = props.open ?? stored
  const setOpen = props.onToggle ?? setStored
  const [full, setFull] = useState(false)
  useEffect(() => {
    if (!full) return
    const esc = (e: KeyboardEvent) => e.key === 'Escape' && setFull(false)
    window.addEventListener('keydown', esc)
    return () => window.removeEventListener('keydown', esc)
  }, [full])
  const shown = open || full
  return (
    <section className={'n-card n-part' + (shown ? '' : ' closed') + (full ? ' full' : '')}>
      <div className="n-part-head">
        <button
          type="button"
          className={'n-part-toggle' + (props.desc ? ' wide' : '')}
          aria-expanded={shown}
          disabled={full}
          onClick={() => setOpen(!open)}
          title={open ? 'Minimize to one line' : 'Expand'}
        >
          <span className="n-part-caret" aria-hidden="true">
            {shown ? '▾' : '▸'}
          </span>
          {props.desc ? (
            <span className="n-part-titles">
              <h2>{props.title}</h2>
              <span className="n-dim">{props.desc}</span>
            </span>
          ) : (
            <h2>{props.title}</h2>
          )}
        </button>
        {props.hint && <Hint text={props.hint} />}
        {props.summary && <span className="n-part-sum">{props.summary}</span>}
        <div className="n-row n-part-actions">
          {props.actions}
          {!props.noFull && (
            <button
              type="button"
              className="n-btn n-part-full"
              aria-pressed={full}
              aria-label={full ? 'Leave full screen' : 'Full screen'}
              title={full ? 'Leave full screen (Esc)' : 'Full screen'}
              onClick={() => setFull(!full)}
            >
              {full ? '✕' : '⛶'}
            </button>
          )}
        </div>
      </div>
      {props.keep ? <div hidden={!shown}>{props.children}</div> : shown && props.children}
    </section>
  )
}

// Split is a screen with a side bar on the right (the V5 files): the bar collapses to a thin
// tab at the side, so the parts get the whole width, and opens again from the tab. Kept per
// screen on this computer.
export function Split(props: { id: string; title: string; hint?: string; side: React.ReactNode; children: React.ReactNode }) {
  const [open, setOpen] = useStored('n-side:' + props.id, true)
  return (
    <div className={'n-split' + (open ? '' : ' side-closed')}>
      <div className="n-split-main">{props.children}</div>
      <aside className="n-side" aria-label={props.title}>
        {open ? (
          <section className="n-card">
            <div className="n-part-head">
              <h2>{props.title}</h2>
              {props.hint && <Hint text={props.hint} />}
              <button type="button" className="n-btn n-part-actions" aria-label={'Collapse ' + props.title + ' to the side'} title="Collapse to the side" onClick={() => setOpen(false)}>
                ▸
              </button>
            </div>
            {props.side}
          </section>
        ) : (
          <button type="button" className="n-side-tab" aria-label={'Show ' + props.title} title={'Show ' + props.title} onClick={() => setOpen(true)}>
            <span aria-hidden="true">◂</span>
            <span className="n-side-vert">{props.title}</span>
          </button>
        )}
      </aside>
    </div>
  )
}

// AboutLine is what this comparison is about, under a monitor's title (user, 2026-11-12): the
// files and when they were saved, the period, the folder; one line each, in place of a
// description. Empty items are left out.
export function AboutLine(props: { items: React.ReactNode[] }) {
  const items = props.items.filter((x) => x !== false && x !== null && x !== undefined && x !== '')
  if (items.length === 0) return null
  return (
    <div className="n-about">
      {items.map((x, i) => (
        <div key={i}>{x}</div>
      ))}
    </div>
  )
}

// useFileTimes asks Go when the files were last saved (no cloud call), again when `again`
// changes (after a comparison). "" for a file that is not chosen or cannot be read.
export function useFileTimes(paths: string[], again: unknown): string[] {
  const [times, setTimes] = useState<string[]>([])
  const key = paths.join('\n')
  useEffect(() => {
    let live = true
    App.FileTimes(paths)
      .then((t) => live && setTimes(t ?? []))
      .catch(() => live && setTimes([]))
    return () => {
      live = false
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, again])
  return times
}

// savedAt is a file's saved time for the about line: "saved 10 Nov 2026 07:30".
export function savedAt(at: string | undefined): string {
  if (!at) return ''
  const d = new Date(at)
  return isNaN(d.getTime()) ? '' : 'saved ' + d.toLocaleString(undefined, { day: '2-digit', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' })
}
