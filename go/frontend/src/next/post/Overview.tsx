// The Post migration overview (phase 20e; phase 20r): the five utilities as cards, each with
// where it stands and the next action only (from the hotel's run folders; no cloud call). The
// file and the newest runs are hover hints here and under the utility's Details.
import type { ui } from '../../wailsjs/go/models'
import { utilityList } from '../../utilities'
import { updateKind, updateShort, updateTitle } from './UpdateScreen'
import { missingKind, missingShort, missingTitle } from './MissingDataScreen'
import { reservationKind, reservationShort, reservationTitle } from './ReservationUtilitiesScreen'
import { Hint, Pill, type Tone } from '../parts'

// state is the card's pill: where the utility stands, from its newest run and its post gate.
function state(c: ui.UtilityCard): { tone: Tone; text: string } {
  if (!c.file) return { tone: 'idle', text: 'No CSV yet' }
  const s = c.last?.mode === 'post' ? c.last.summary : undefined
  if (s && (s.failed ?? 0) > 0) return { tone: 'bad', text: s.failed + ' failed in the last post' }
  if (c.waiting > 0) return { tone: 'warn', text: c.waiting + ' waiting' }
  if (s) return { tone: 'ok', text: 'Posted' }
  if (c.postOpen) return { tone: 'ok', text: 'Ready to post' }
  return { tone: 'idle', text: 'Check needed' }
}

// next is the card's one button; every one opens the utility, where the action is.
function next(c: ui.UtilityCard | undefined): string {
  if (!c) return 'Open'
  if (!c.file) return 'Choose the CSV'
  const s = c.last?.mode === 'post' ? c.last.summary : undefined
  if (s && (s.failed ?? 0) > 0) return 'See the errors'
  if (c.waiting > 0) return 'Check the waiting lines'
  if (s) return 'Open'
  if (c.postOpen) return 'Post'
  return 'Check'
}

export default function Overview(props: { cards?: ui.UtilityCard[]; onOpen: (kind: string) => void }) {
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <h1>Post migration<Hint text="Ledgers, out of order rooms and room status from the V5 CSV exports. Each utility checks its file by itself, then posts after the hotel code is typed and reads back every line." /></h1>
      <div className="n-cards">
        {utilityList.map((u) => {
          const c = props.cards?.find((x) => x.kind === u.kind)
          const st = c ? state(c) : { tone: 'idle' as Tone, text: 'Reading…' }
          return (
            <section key={u.kind} className="n-card n-hotel-card" aria-label={u.title}>
              <h2>
                {u.title}
                <Hint text={u.short} />
              </h2>
              <Pill tone={st.tone}>{st.text}</Pill>
              <button type="button" className="n-btn primary" onClick={() => props.onOpen(u.kind)} title={(c?.file ? c.file + ' · ' : '') + 'Open ' + u.title}>
                {next(c)}
              </button>
            </section>
          )
        })}
        <section className="n-card n-hotel-card" aria-label={missingTitle}>
          <h2>
            {missingTitle}
            <Hint text={missingShort + ' Run it once the records are migrated; a line whose record is not migrated yet waits.'} />
          </h2>
          <Pill tone="idle">During the migration</Pill>
          <button type="button" className="n-btn primary" onClick={() => props.onOpen(missingKind)} title={'Open ' + missingTitle}>
            Open
          </button>
        </section>
        <section className="n-card n-hotel-card" aria-label={updateTitle}>
          <h2>
            {updateTitle}
            <Hint text={updateShort + ' Run it once the migration is complete.'} />
          </h2>
          <Pill tone="idle">After the migration</Pill>
          <button type="button" className="n-btn primary" onClick={() => props.onOpen(updateKind)} title={'Open ' + updateTitle}>
            Open
          </button>
        </section>
        <section className="n-card n-hotel-card" aria-label={reservationTitle}>
          <h2>
            {reservationTitle}
            <Hint text={reservationShort + ' Run it once the reservations are migrated.'} />
          </h2>
          <Pill tone="idle">After the migration</Pill>
          <button type="button" className="n-btn primary" onClick={() => props.onOpen(reservationKind)} title={'Open ' + reservationTitle}>
            Open
          </button>
        </section>
      </div>
    </div>
  )
}
