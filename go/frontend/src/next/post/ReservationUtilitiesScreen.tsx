// Reservation utilities (phases 41a, 52): check in, cancel or share OPERA Cloud reservations from a CSV list of
// V5 confirmation numbers, after the migration. The tabs are the Go actions whose screen is
// "reservation" (App.UpdateActions, internal/update/reservation_actions.go); each tab stays mounted
// while another is shown, so its check and post are still there.
import { useEffect, useState } from 'react'
import { App } from '../../api'
import type { ui } from '../../wailsjs/go/models'
import { Hint, StoreNotice } from '../parts'
import ReservationActionTab, { type ResActionText } from './ReservationActionTab'

export const reservationKind = 'reservation-utilities'
export const reservationTitle = 'Reservation utilities'
export const reservationShort = 'Check in, cancel or share OPERA Cloud reservations from a CSV list of V5 confirmation numbers.'
export const reservationScreen = 'reservation'

const texts: Record<string, ResActionText> = {
  'reservation-checkin': {
    action: 'reservation-checkin',
    short: 'Checks in the reservations of a list of V5 confirmation numbers.',
    intro:
      'CSV columns: CONFIRMATION_NO (V5 confirmation number) and ROOM (V5 room; empty = the room it holds). A line is ready when the reservation arrives on the business date and has a room; one without a room gets the CSV room first. Check only reads.',
    verb: 'Check in',
    busy: 'Checking in',
    noun: ['reservation', 'reservations'],
    done: 'already in house',
    changed: 'checked in and read back',
    ready: 'to check in',
  },
  'reservation-cancel': {
    action: 'reservation-cancel',
    short: 'Cancels the reservations of a list of V5 confirmation numbers.',
    intro:
      'CSV columns: CONFIRMATION_NO (V5 confirmation number), CANCELLATION_REASON (V5 code, required), CANCELLATION_COMMENT and CANCELLATION_NO (optional). A reservation in house, checked out or due out is never cancelled. Check only reads.',
    verb: 'Cancel reservations',
    busy: 'Cancelling',
    noun: ['reservation', 'reservations'],
    done: 'already cancelled',
    changed: 'cancelled and read back',
    ready: 'to cancel',
  },
  'reservation-share': {
    action: 'reservation-share',
    short: 'Combines shares: each line joins a reservation to the main leg it names.',
    intro:
      'CSV columns: CONFIRMATION_NO (the leg that joins) and SHARE_WITH (the main leg, which keeps the whole rate). For 3 or more legs, give each the same SHARE_WITH. Both must be Reserved or Due in; a reservation already in another share is an error. Check only reads.',
    verb: 'Combine shares',
    busy: 'Combining',
    noun: ['share', 'shares'],
    done: 'already shared',
    changed: 'shared and read back',
    ready: 'to share',
  },
}

type Props = { hotelId: string; active: boolean; running: string; onBack: () => void; onRunning: (title: string, on: boolean) => void }

export default function ReservationUtilitiesScreen(props: Props) {
  const [actions, setActions] = useState<ui.UpdateAction[]>([])
  const [tab, setTab] = useState('')
  const [busy, setBusy] = useState('')
  useEffect(() => {
    App.UpdateActions().then((all) => {
      const a = (all ?? []).filter((x) => x.screen === reservationScreen && texts[x.name])
      setActions(a)
      setTab((t) => t || a[0]?.name || '')
    })
  }, [])
  const running = (title: string) => (on: boolean) => {
    setBusy(on ? title : '')
    props.onRunning(reservationTitle + ': ' + title, on)
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <div className="n-row">
        <button type="button" className="n-btn" onClick={props.onBack} disabled={!!busy} title={busy ? 'Wait for the task to finish, or stop it' : 'Back to the utilities'}>
          ← All utilities
        </button>
      </div>
      <h1>
        {reservationTitle}
        <Hint text={reservationShort + ' Each tab checks first (read-only), then posts after the hotel code is typed and reads every reservation back.'} />
      </h1>
      <StoreNotice active={props.active} recheck={busy} />
      <nav className="n-tabs" role="tablist" aria-label={reservationTitle}>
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
      {actions.map((a) => (
        <div key={a.name} role="tabpanel" hidden={tab !== a.name}>
          <ReservationActionTab text={texts[a.name]} hotelId={props.hotelId} active={props.active && tab === a.name} running={props.running} onRunning={running(a.title)} />
        </div>
      ))}
    </div>
  )
}
