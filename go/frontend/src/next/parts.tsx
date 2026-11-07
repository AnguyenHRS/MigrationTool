// Small parts of the new layout (phase 20a): status pill, environment badge, hotel bar, step bar.
import type { config, ui } from '../wailsjs/go/models'

export type Tone = 'ok' | 'warn' | 'bad' | 'idle'

// Pill is a status pill: green ok, amber warn, red bad, grey idle (not started).
export function Pill(props: { tone: Tone; children: React.ReactNode }) {
  return <span className={'n-pill ' + props.tone}>{props.children}</span>
}

// EnvBadge says which OPERA Cloud system the hotel's .env points at: green UAT (host ends in
// oc-test.com), red PRODUCTION otherwise. Only the host is read, never a credential.
export function EnvBadge(props: { env?: config.EnvStatus }) {
  const env = props.env
  if (!env?.host)
    return (
      <span className="n-env unknown" title="No OPERA Cloud address in the .env file yet">
        No system set
      </span>
    )
  if (env.uat)
    return (
      <span className="n-env uat" title={env.host}>
        <svg width="12" height="12" viewBox="0 0 12 12" aria-hidden="true">
          <circle cx="6" cy="6" r="5" fill="var(--n-ok-dot)" />
        </svg>
        UAT · test system
      </span>
    )
  return (
    <span
      className="n-env prod"
      title={env.host + (env.allowProduction ? '' : ' — refused: ALLOW_PRODUCTION is not set in the .env file')}
    >
      PRODUCTION{env.allowProduction ? '' : ' · refused'}
    </span>
  )
}

export type HotelTab = 'migration' | 'tracking' | 'availability' | 'post' | 'credentials'
export const hotelTabs: { id: HotelTab; label: string }[] = [
  { id: 'migration', label: 'Migration' },
  { id: 'tracking', label: 'Reservation tracking' },
  { id: 'availability', label: 'Availability balance' },
  { id: 'post', label: 'Post migration' },
  { id: 'credentials', label: 'OHIP credentials' },
]

// HotelBar shows the hotel being worked on (its folder, <HotelID>-UAT or -PRD), its tabs and
// the way back to Home.
export function HotelBar(props: { hotel: ui.HotelCard; tab: HotelTab; onTab: (t: HotelTab) => void; onSwitch: () => void }) {
  return (
    <nav className="n-hotel" aria-label="Hotel">
      <div className="n-hotel-id">
        <span className="n-hotel-code" aria-hidden="true">
          {props.hotel.hotelId.slice(0, 3)}
        </span>
        <span style={{ fontWeight: 600, fontSize: 15 }}>{'Hotel ' + props.hotel.key}</span>
        <button type="button" className="n-btn" onClick={props.onSwitch} title="Back to the list of hotels">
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
}

// StepBar is the guided migration's step bar: numbered steps, a check mark on the ones that are
// done (user decision after 20c: a step passed but not done keeps its number, so the tick never
// contradicts its status pill), the current one outlined.
export function StepBar(props: { steps: Step[]; current: number; onPick: (i: number) => void }) {
  return (
    <nav className="n-steps" aria-label="Migration steps">
      <ol>
        {props.steps.map((s, i) => {
          const done = s.done
          return (
            <li key={s.label}>
              <button
                type="button"
                className={'n-step' + (done ? ' done' : '')}
                aria-current={i === props.current ? 'step' : undefined}
                onClick={() => props.onPick(i)}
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
