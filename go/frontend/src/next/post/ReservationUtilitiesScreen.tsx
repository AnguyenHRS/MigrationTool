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
      'One line per reservation: CONFIRMATION_NO (the V5 confirmation number, the PMSID the migration posted it with) and ROOM (the V5 room, through RoomsMapping; empty = the room the reservation holds in OPERA Cloud). The reservation is found in the job store, else by its PMSID in OPERA Cloud. A line is ready when the reservation is Reserved or Due in, arrives on the business date (OPERA Cloud checks in only today\'s arrivals) and has a room; a CSV room other than the one it holds is an error. A reservation without a room gets the CSV room assigned first. Setting checkInIgnoreWarnings applies as in the migration. Check reads OPERA Cloud and sends nothing.',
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
      'One line per reservation: CONFIRMATION_NO (the V5 confirmation number, the PMSID), CANCELLATION_REASON (the V5 reason code, through CancellationReasonCodesMapping; required), CANCELLATION_COMMENT and CANCELLATION_NO (the V5 cancellation number, kept as the external cancellation ID), both optional. The reservation is found in the job store, else by its PMSID in OPERA Cloud. A reservation in house, checked out or due out is never cancelled. Check reads OPERA Cloud and sends nothing.',
    verb: 'Cancel reservations',
    busy: 'Cancelling',
    noun: ['reservation', 'reservations'],
    done: 'already cancelled',
    changed: 'cancelled and read back',
    ready: 'to cancel',
  },
  'reservation-share': {
    action: 'reservation-share',
    short: 'Shares reservations: each line joins a reservation to the main leg it names.',
    intro:
      'One line per leg that joins: CONFIRMATION_NO (its V5 confirmation number, the PMSID) and SHARE_WITH (the V5 confirmation number of the main leg, the one that keeps the whole rate). For a share of 3 or more, list each leg with the same SHARE_WITH; they join one after the other. Both reservations are found in the job store, else by their PMSID, and must be Reserved or Due in. The share room is the main leg\'s, else the joining leg\'s; two different rooms are an error, and a leg without the room gets it after the join. A reservation that already shares with another one is an error: break that share in OPERA Cloud first. A pair the V5 export does not share is a warning: a later migration update of either reservation breaks the share again. Check reads OPERA Cloud and sends nothing.',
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
