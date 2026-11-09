// The Post migration overview (phase 20e): the five utilities as cards, each with its CSV file,
// where it stands and its newest runs (from the hotel's run folders; no cloud call). A card
// opens the utility.
import type { ui } from '../../wailsjs/go/models'
import { reportTitle, utilityList } from '../../utilities'
import { Hint, Pill, type Tone } from '../parts'

// state is the card's pill. The newest run of a kind may be of another file than the one chosen
// now, so the counts below the pill say which run they come from.
function state(c: ui.UtilityCard): { tone: Tone; text: string } {
  if (!c.file) return { tone: 'idle', text: 'No CSV yet' }
  const s = c.last?.mode === 'post' ? c.last.summary : undefined
  if (s && (s.failed ?? 0) > 0) return { tone: 'bad', text: s.failed + ' failed in the last post' }
  if (c.waiting > 0) return { tone: 'warn', text: c.waiting + ' waiting' }
  if (s) return { tone: 'ok', text: 'Posted' }
  if (c.postOpen) return { tone: 'ok', text: 'Ready to post' }
  return { tone: 'idle', text: 'Check needed' }
}

// runText is "post 20261108-101500: changed 3, done 2".
function runText(r: ui.LastRun): string {
  const counts = Object.entries(r.summary ?? {})
    .filter(([, n]) => n > 0)
    .map(([k, n]) => k + ' ' + n)
    .join(', ')
  return r.mode + ' ' + r.run + (counts ? ': ' + counts : '')
}

export default function Overview(props: { cards?: ui.UtilityCard[]; onOpen: (kind: string) => void }) {
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <h1>Post migration<Hint text="Ledgers, out of order rooms and room status from the V5 CSV exports. Each utility checks its file, runs a dry run, then posts and reads back every line." /></h1>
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
              <div className="n-dim mono" style={{ overflowWrap: 'anywhere' }} title={c?.file}>
                {c?.file ? c.file.split(/[\\/]/).pop() : 'No CSV file chosen'}
              </div>
              {c?.last && <div className="n-dim">Last run: {runText(c.last)}</div>}
              {u.kind in reportTitle && <div className="n-dim">{c?.compare ? 'Checked against V5 report: ' + runText(c.compare) : 'Not checked against the V5 report yet'}</div>}
              <button type="button" className="n-btn primary" onClick={() => props.onOpen(u.kind)} title={'Open ' + u.title}>
                Open
              </button>
            </section>
          )
        })}
      </div>
    </div>
  )
}
