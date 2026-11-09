// Step 1 Connect (phase 20c): the hotel and its OPERA Cloud address, Test connection, and under
// "More options" the posting settings (with the card-number switch behind the day code) and
// the old tool's database. The keys themselves are edited on the OHIP credentials tab.
import { useEffect, useState } from 'react'
import { App, errorText } from '../../api'
import type { config, ui } from '../../wailsjs/go/models'
import { Log } from '../../components'
import { Postings } from '../../screens/Connection'
import OldToolDb from '../../screens/OldToolDb'
import { Hint, Pill } from '../parts'
import type { Migration } from './migration'

export default function Connect(props: { m: Migration; hotel: ui.HotelCard; onCredentials: () => void; onNext: () => void }) {
  const { test, setTest } = props.m
  const [env, setEnv] = useState<config.EnvStatus>()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [more, setMore] = useState(false)
  useEffect(() => {
    App.EnvStatus()
      .then(setEnv)
      .catch((e) => setErr(errorText(e)))
  }, [props.hotel.key])

  const run = async () => {
    setBusy(true)
    setErr('')
    setTest(undefined)
    try {
      setTest(await App.TestConnection())
    } catch (e) {
      setErr(errorText(e))
    }
    setBusy(false)
  }
  const ok = test?.exitCode === 0
  return (
    <>
      <h1>Connect to OPERA Cloud<Hint text="Check that the tool can reach the hotel in OPERA Cloud. Nothing is sent yet." /></h1>
      <section className="n-card n-form">
        <dl className="n-paths">
          <div>
            <dt>Hotel</dt>
            <dd className="mono">{env?.hotelId || props.hotel.hotelId}</dd>
          </div>
          <div>
            <dt>OPERA Cloud address</dt>
            <dd className="mono">{env?.host || 'not set'}</dd>
          </div>
          <div>
            <dt>System</dt>
            <dd>{props.hotel.production ? 'Production' : 'UAT (test)'}</dd>
          </div>
        </dl>
        {env && env.problems.length > 0 && (
          <div className="n-msg err">
            {env.problems.map((p) => (
              <div key={p}>{p}</div>
            ))}
          </div>
        )}
        {props.hotel.problem && <div className="n-msg err">{props.hotel.problem}</div>}
        <div className="n-row">
          <button type="button" className="n-btn primary" onClick={run} disabled={busy} title="Gets a token and reads the hotel's business date. Read-only.">
            {busy ? 'Testing…' : 'Test connection'}
          </button>
          <button type="button" className="n-btn" onClick={props.onCredentials} title="The address and OHIP keys of this hotel (.env); secrets are never shown">
            Change this hotel's OHIP credentials
          </button>
          {test && <Pill tone={ok ? 'ok' : 'bad'}>{ok ? 'Connected' : 'Failed'}</Pill>}
          {test?.text && <span className="mono">{test.text}</span>}
        </div>
        {err && <div className="n-msg err">{err}</div>}
        {test && !ok && <Log lines={test.log} />}
      </section>

      <section className="n-card n-more">
        <button
          type="button"
          className="n-disclose"
          aria-expanded={more}
          onClick={() => setMore(!more)}
          title="Cashier, payment methods, transaction code, day-use rate, card numbers and the old tool's database"
        >
          <span>More options (posting settings, card numbers, old tool database)</span>
          <span aria-hidden="true">{more ? '−' : '+'}</span>
        </button>
        {more && (
          <div className="n-old">
            <Postings />
            <OldToolDb />
          </div>
        )}
      </section>
      <footer className="n-foot">
        <span />
        <button type="button" className="n-btn primary" onClick={props.onNext} title="Step 2: read the V5 export">
          Next: Check the V5 files
        </button>
      </footer>
    </>
  )
}
