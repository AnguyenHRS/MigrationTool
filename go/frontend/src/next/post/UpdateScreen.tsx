// Update OPERA Cloud (phase 22c): changes made to OPERA Cloud after the migration is finished, one
// tab each. The tabs are the Go actions (App.UpdateActions, internal/update) in their order; each
// has a screen of its own below. A new update is its Go action plus one entry in screens. Every
// tab stays mounted while another is shown, so its check and post are still there.
import { useEffect, useState } from 'react'
import { App } from '../../api'
import type { ui } from '../../wailsjs/go/models'
import { Hint, StoreNotice } from '../parts'
import ARAccountsTab from './ARAccountsTab'
import RemoveKeywordsTab from './RemoveKeywordsTab'

export const updateKind = 'update'
export const updateTitle = 'Update OPERA Cloud'
export const updateShort = 'Changes made to OPERA Cloud after the migration is finished, such as removing the V5 ID keywords or creating the AR accounts on the hotel list.'

// running: a task of another screen is running (a tab never starts its own check then).
type TabProps = { hotelId: string; active: boolean; running: string; onRunning: (on: boolean) => void }

// screens: each action's own screen, by action name.
const screens: Record<string, (p: TabProps) => JSX.Element> = {
  'remove-stamp': (p) => <RemoveKeywordsTab {...p} />,
  'ar-accounts': (p) => <ARAccountsTab {...p} />,
}

export default function UpdateScreen(props: { hotelId: string; active: boolean; running: string; onBack: () => void; onRunning: (title: string, on: boolean) => void }) {
  const [actions, setActions] = useState<ui.UpdateAction[]>([])
  const [tab, setTab] = useState('')
  const [busy, setBusy] = useState('')
  useEffect(() => {
    // The actions with a group are Update missing data fields (phase 24b), those with a screen the
    // Reservation utilities (phase 41a): their own screens.
    App.UpdateActions().then((all) => {
      const a = (all ?? []).filter((x) => !x.group && !x.screen)
      setActions(a)
      setTab((t) => t || a[0]?.name || '')
    })
  }, [])
  const running = (title: string) => (on: boolean) => {
    setBusy(on ? title : '')
    props.onRunning(updateTitle + ': ' + title, on)
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <div className="n-row">
        <button type="button" className="n-btn" onClick={props.onBack} disabled={!!busy} title={busy ? 'Wait for the task to finish, or stop it' : 'Back to the utilities'}>
          ← All utilities
        </button>
      </div>
      <h1>
        {updateTitle}
        <Hint text={updateShort + ' Each tab checks first (read-only), then posts after the hotel code is typed and reads every record back.'} />
      </h1>
      <StoreNotice active={props.active} recheck={busy} />
      <nav className="n-tabs" role="tablist" aria-label={updateTitle}>
        {actions.map((a) => (
          <button
            key={a.name}
            type="button"
            role="tab"
            className="n-tab"
            aria-selected={tab === a.name}
            aria-current={tab === a.name ? 'page' : undefined}
            onClick={() => setTab(a.name)}
            disabled={!!busy && busy !== a.title}
            title={busy && busy !== a.title ? 'Wait for ' + busy + ' to finish' : a.title}
          >
            {a.title}
          </button>
        ))}
      </nav>
      {actions.map((a) => {
        const screen = screens[a.name]
        return (
          <div key={a.name} role="tabpanel" hidden={tab !== a.name}>
            {screen ? screen({ hotelId: props.hotelId, active: props.active && tab === a.name, running: props.running, onRunning: running(a.title) }) : <div className="n-dim">This update has no screen yet.</div>}
          </div>
        )
      })}
    </div>
  )
}
