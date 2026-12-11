// Step 1 Connect (phase 20c; for the casual user, phase 20l): one card that follows the
// situation (testing, connected, not connected) with the one button that comes next. The test
// (a token and the business date, read-only) runs by itself when the step opens, once per
// hotel; a failure shows its reason and waits for Test again or a credentials save. The log is
// under Details; once connected the posting settings are checked against OPERA Cloud's lists
// (phase 23f; read-only, blocks nothing). Migration postings holds the posting settings; the
// card-number switch and the old tool's database are on the Settings tab (user, 2026-12-11). The keys open from Edit on this card (phase 23g:
// no tab), always there and the first button when the keys are at fault.
// The licence block (phase 30c) sits next to the Connect card, Connect first; without a valid
// licence the Connect card is only the hotel line with Edit (the credentials name the hotel the
// licence must match) and nothing else shows below.
import { useEffect, useState } from 'react'
import { failure, output } from '../../api'
import type { ui } from '../../wailsjs/go/models'
import { Log } from '../../components'
import { Postings, postingFields } from '../../screens/Postings'
import { Attention, Disclose, Pill, StepHead } from '../parts'
import ChildBuckets, { bucketField } from './ChildBuckets'
import LicenceCard from './Licence'
import type { Migration } from './migration'

interface Ping {
  businessDate?: string
  hotelId?: string
}

// keysAtFault: the failure is the keys' or the hotel ID's (token refused, wrong app key or
// hotel), so Test again would fail the same way; the way out is the OHIP credentials.
function keysAtFault(reason: string): boolean {
  return /HTTP 40[013]\b/.test(reason)
}

export default function Connect(props: {
  m: Migration
  hotel: ui.HotelCard
  active: boolean
  licence?: ui.LicenceState
  onLicence: (l: ui.LicenceState) => void
  onCredentials: () => void
  onNext: () => void
}) {
  const { m, hotel } = props
  // Migration postings opens from a Needs attention item too (UI review 2026-12-11), so the fix is one click away.
  const [moreOpen, setMoreOpen] = useState(false)
  const env = hotel.env
  // Reasons found without a call: the test is not run until the credentials are fixed.
  const licensed = !!props.licence?.open
  const setup: string[] = [...(hotel.problem ? [hotel.problem] : []), ...(!env.exists ? ['No .env file for this hotel.'] : []), ...(env.problems ?? [])]

  useEffect(() => {
    if (props.active && licensed && setup.length === 0 && !m.testing && m.testFor !== hotel.key) m.runTest(hotel.key)
  }, [props.active, licensed, hotel.key, setup.length, m.testing, m.testFor])

  const ok = m.test?.exitCode === 0
  const ping = ok ? output<Ping>(m.test) : undefined
  const reason = m.testErr || (m.test && !ok ? failure(m.test) || 'the test failed (see the log under Details)' : '')
  const situation = setup.length > 0 ? 'setup' : m.testing ? 'testing' : ok ? 'connected' : reason ? 'failed' : 'waiting'
  // Posting settings OPERA Cloud does not have (phase 23f): named under Needs attention with
  // the fix; they block nothing (preflight still decides at the post).
  const notInCloud = situation === 'connected' ? postingFields(m.postings).filter((f) => f.status === 'notInCloud') : []
  // Child buckets read from OPERA Cloud that could not be saved (phase 26a): Child ages says why.
  const buckets = situation === 'connected' ? bucketField(m.postings) : undefined
  const credentialsFirst = situation === 'setup' || (situation === 'failed' && keysAtFault(reason))

  const editBtn = (primary: boolean) => (
    <button
      type="button"
      className={'n-btn' + (primary ? ' primary' : '')}
      onClick={props.onCredentials}
      disabled={!!m.running}
      title={m.running ? `Wait for ${m.running} to finish, or stop it` : 'This hotel\'s OPERA Cloud address and keys; secrets are never shown. The test runs again after a save.'}
    >
      Edit
    </button>
  )
  const testBtn = (primary: boolean) => (
    <button type="button" className={'n-btn' + (primary ? ' primary' : '')} onClick={() => m.runTest(hotel.key)} disabled={m.testing} title={m.testing ? 'The test is running' : "Gets a token and reads the hotel's business date. Read-only."}>
      Test again
    </button>
  )
  const system = hotel.production ? 'Production' : 'UAT (test)'

  return (
    <>
      <StepHead
        title="Connect to OPERA Cloud"
        hint="The tool checks by itself that it can reach the hotel in OPERA Cloud (a token and the business date). Nothing is sent."
        next={{ label: 'Next: Check the V5 files', title: 'Step 2: read the V5 export', onClick: props.onNext, step: 1 }}
      />
      <div className="n-pair">
        {!licensed && (
          <section className="n-card n-form">
            <div className="n-row">
              <span>
                Hotel <span className="mono">{hotel.hotelId}</span> on {system}
              </span>
              {env.host && <span className="n-dim mono">{env.host}</span>}
              {editBtn(false)}
            </div>
          </section>
        )}
        {licensed && (
          <section className="n-card n-form" aria-live="polite">
            {situation === 'connected' && (
              <>
                <div className="n-row">
                  <Pill tone="ok">Connected</Pill>
                  <span>
                    Hotel <span className="mono">{ping?.hotelId || hotel.hotelId}</span> on {system}
                    {ping?.businessDate && (
                      <>
                        , business date <span className="mono">{ping.businessDate}</span>
                      </>
                    )}
                  </span>
                </div>
                <div className="n-dim mono">{env.host}</div>
                <div className="n-row">
                  {testBtn(false)}
                  {editBtn(false)}
                </div>
              </>
            )}
            {(situation === 'testing' || situation === 'waiting') && (
              <div className="n-row">
                <Pill tone="idle">Testing…</Pill>
                <span>
                  Connecting to hotel <span className="mono">{hotel.hotelId}</span> on {system}
                </span>
                <span className="n-dim mono">{env.host}</span>
                {editBtn(false)}
              </div>
            )}
            {(situation === 'setup' || situation === 'failed') && (
              <>
                <div className="n-row">
                  <Pill tone="bad">Not connected</Pill>
                  <span>
                    Hotel <span className="mono">{hotel.hotelId}</span> on {system}
                  </span>
                  {env.host && <span className="n-dim mono">{env.host}</span>}
                </div>
                <div className="n-row">
                  {credentialsFirst ? editBtn(true) : testBtn(true)}
                  {credentialsFirst ? situation === 'failed' && testBtn(false) : editBtn(false)}
                </div>
              </>
            )}
          </section>
        )}
        <LicenceCard licence={props.licence} onChanged={props.onLicence} disabled={m.running ? `Wait for ${m.running} to finish, or stop it` : ''} />
      </div>

      {licensed && (
        <>
          {(situation === 'setup' || situation === 'failed') && (
            <Attention
              items={(situation === 'setup' ? setup : [reason]).map((r) => ({
                key: r,
                fix: credentialsFirst ? 'Press Edit and correct the OHIP credentials of this hotel; the test runs again after the save.' : 'Check the network or OPERA Cloud, then Test again.',
                detail: r,
              }))}
            />
          )}

          {situation === 'connected' && (
            <Attention
              items={[
                ...notInCloud.map((f) => ({
                  key: f.key,
                  fix: (
                    <div className="n-row">
                      <span>{f.fix ?? `Edit Migration postings: ${f.label}.`}</span>
                      <button type="button" className="n-btn" onClick={() => setMoreOpen(true)} title="Open the Migration postings below">
                        Open Migration postings
                      </button>
                    </div>
                  ),
                  detail: `${f.label}: ${f.message}.`,
                })),
                ...(buckets?.status === 'differs' ? [{ key: buckets.key, fix: 'The child buckets read from OPERA Cloud could not be saved: see Child ages below.', detail: `Child buckets: ${buckets.message}.` }] : []),
              ]}
            />
          )}

          {m.test && (
            <Disclose label="Details (the test's log)" title="What the test did: the token request and the business date read">
              {m.test.log.length > 0 ? <Log lines={m.test.log} /> : <span className="n-dim">No log lines.</span>}
              {env.path && <div className="n-dim mono">.env: {env.path}</div>}
            </Disclose>
          )}

          <Disclose label="Child ages (OPERA Cloud child buckets)" title="The child buckets OPERA Cloud sorts children into by age, read and saved for this hotel when Step 1 connects">
            <ChildBuckets check={situation === 'connected' ? m.postings : undefined} checking={m.checkingPostings} />
          </Disclose>

          <Disclose label="Migration postings (cashier, payment methods, codes, language, keyword type)" title="The OPERA Cloud codes the migration posts with" open={moreOpen} onToggle={setMoreOpen}>
            <Postings check={m.postings} checkErr={m.postingsErr} checking={m.checkingPostings} onSaved={() => void m.checkPostings(hotel.key)} />
          </Disclose>
        </>
      )}
    </>
  )
}
