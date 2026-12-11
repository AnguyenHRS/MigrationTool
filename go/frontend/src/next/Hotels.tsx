// Hotel workspaces in the new layout (phase 20b, decisions.md 2026-11-07): Home with a card per
// hotel folder, Add hotel, and the selected hotel's OHIP credentials. Every file of a hotel
// lives in hotels/<HotelID>-UAT or hotels/<HotelID>-PRD; the screens never see a secret value,
// only whether each key is set.
import { useEffect, useState } from 'react'
import { App, errorText, Result } from '../api'
import type { config, ui } from '../wailsjs/go/models'
import { Hint, Pill } from './parts'

// SystemBadge says which system a hotel folder is for: green UAT, red PRODUCTION.
export function SystemBadge(props: { production: boolean }) {
  return props.production ? (
    <span className="n-env prod" title="This hotel's production system: posts reach the live hotel">
      PRODUCTION
    </span>
  ) : (
    <span className="n-env uat" title="This hotel's UAT (test) system">
      <svg width="12" height="12" viewBox="0 0 12 12" aria-hidden="true">
        <circle cx="6" cy="6" r="5" fill="var(--n-ok-dot)" />
      </svg>
      UAT · test system
    </span>
  )
}

function Message(props: { msg?: { kind: 'ok' | 'err'; text: string } }) {
  if (!props.msg) return null
  return (
    <div className={'n-msg ' + props.msg.kind} role={props.msg.kind === 'err' ? 'alert' : 'status'}>
      {props.msg.text}
    </div>
  )
}

// credentialsNote is the card's one-line state of the .env.
function credentialsNote(c: ui.HotelCard): React.ReactNode {
  if (c.problem) return <Pill tone="bad">Refused</Pill>
  const keys = ['OHIP_URL', 'OHIP_CLIENT_ID', 'OHIP_CLIENT_SECRET', 'OHIP_APP_KEY', 'OHIP_ENTERPRISE_ID']
  const missing = keys.filter((k) => !c.env.set?.[k]).length
  if (missing > 0) return <Pill tone="warn">{missing === 1 ? '1 key missing' : missing + ' keys missing'}</Pill>
  return <Pill tone="ok">Credentials set</Pill>
}

// migrationNote is the card's migration state: the "migration complete" mark of Step 6 Verify
// (phase 20h), flagged when a post started after it.
function migrationNote(c: ui.HotelCard): React.ReactNode {
  if (!c.completed) return <Pill tone="idle">Migration not complete</Pill>
  const day = new Date(c.completed.at).toLocaleDateString(undefined, { day: '2-digit', month: 'short', year: 'numeric' })
  if (c.postedSinceComplete) return <Pill tone="warn">{'Complete ' + day + ' · posted again since, verify again'}</Pill>
  if (c.openSteps > 0) return <Pill tone="warn">{'Complete ' + day + ' · open steps, verify again'}</Pill>
  return <Pill tone="ok">{'Migration complete ' + day}</Pill>
}

// Home lists the hotel folders; picking one opens its migration. Edit (phase 23g) opens the
// hotel and its OHIP credentials (Go reads and saves the open hotel's .env only). locked: the
// reason Open and Edit wait (a task runs); note: the line of the test after a credentials save.
export function Home(props: { onOpened: () => void; onAdd: () => void; onEdit: () => void; locked?: string; note?: { kind: 'ok' | 'err' | 'idle'; text: string } }) {
  const [hotels, setHotels] = useState<ui.HotelCard[]>()
  const [msg, setMsg] = useState<{ kind: 'ok' | 'err'; text: string }>()
  const [busy, setBusy] = useState('')

  useEffect(() => {
    App.Hotels()
      .then(setHotels)
      .catch((e) => setMsg({ kind: 'err', text: errorText(e) }))
  }, [])

  const open = async (key: string, then: () => void) => {
    setBusy(key)
    setMsg(undefined)
    try {
      await App.SelectHotel(key)
      then()
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
    setBusy('')
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <div style={{ display: 'flex', flexWrap: 'wrap', gap: 12, alignItems: 'center', justifyContent: 'space-between' }}>
        <h1>
          Hotels
          <Hint text="Open a hotel to work on its migration. The UAT and production systems of a hotel each have their own folder; a red PRODUCTION badge marks the live system." />
        </h1>
        <button type="button" className="n-btn primary" onClick={props.onAdd}>
          Add hotel
        </button>
      </div>
      <Message msg={msg} />
      {props.note && (
        <div className={'n-msg' + (props.note.kind === 'idle' ? '' : ' ' + props.note.kind)} role="status">
          {props.note.text}
        </div>
      )}
      {hotels && hotels.length === 0 && (
        <section className="n-card">
          <p>No hotel yet. Add the first one.</p>
        </section>
      )}
      <div className="n-cards">
        {hotels?.map((h) => (
          <section key={h.key} className={'n-card n-hotel-card' + (h.selected ? ' selected' : '')} aria-label={'Hotel ' + h.key}>
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8, alignItems: 'center', justifyContent: 'space-between', width: '100%' }}>
              <span className="mono" style={{ fontSize: 18 }}>
                {h.hotelId}
              </span>
              <SystemBadge production={h.production} />
            </div>
            <div className="n-dim mono" title={h.env.url || 'No OPERA Cloud address yet'}>
              {h.env.host || 'No address yet'}
            </div>
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8 }}>
              {credentialsNote(h)}
              {migrationNote(h)}
              {h.selected && <Pill tone="idle">Open now</Pill>}
            </div>
            {h.problem && <p className="n-bad-text">{h.problem}</p>}
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8 }}>
              <button type="button" className="n-btn" disabled={!!busy || !!props.locked} title={props.locked || undefined} onClick={() => open(h.key, props.onOpened)}>
                {busy === h.key ? 'Opening…' : h.selected ? 'Continue' : 'Open'}
              </button>
              <button
                type="button"
                className="n-btn"
                disabled={!!busy || !!props.locked}
                onClick={() => open(h.key, props.onEdit)}
                title={props.locked || "This hotel's OPERA Cloud address and keys; secrets are never shown. The connection test runs after a save."}
              >
                Edit
              </button>
            </div>
          </section>
        ))}
      </div>
    </div>
  )
}

// AddHotel creates a hotel folder. Production needs the Hotel ID typed again; the mapping is
// copied from another hotel, never from the shared mapping folder.
export function AddHotel(props: { onDone: (key: string) => void; onCancel: () => void }) {
  const [hotels, setHotels] = useState<ui.HotelCard[]>([])
  const [id, setId] = useState('')
  const [prod, setProd] = useState(false)
  const [confirmId, setConfirmId] = useState('')
  const [from, setFrom] = useState('')
  const [msg, setMsg] = useState<{ kind: 'ok' | 'err'; text: string }>()
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    App.Hotels()
      .then((h) => {
        setHotels(h)
        setFrom((h.find((x) => x.selected) ?? h[0])?.key ?? '')
      })
      .catch((e) => setMsg({ kind: 'err', text: errorText(e) }))
  }, [])

  const hotelId = id.trim().toUpperCase()
  const ready = hotelId !== '' && (!prod || confirmId.trim().toUpperCase() === hotelId) && (hotels.length === 0 || from !== '')
  const save = async () => {
    setBusy(true)
    setMsg(undefined)
    try {
      const c = await App.AddHotel({ hotelId, production: prod, confirmId, mappingFrom: from })
      await App.SelectHotel(c.key)
      props.onDone(c.key)
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
    setBusy(false)
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <h1>Add hotel<Hint text="A new folder for one hotel and one system. Enter its OHIP keys on the next screen." /></h1>
      <Message msg={msg} />
      <section className="n-card n-form">
        <label>
          <span>OPERA Cloud Hotel ID</span>
          <input className="mono" value={id} onChange={(e) => setId(e.target.value)} title="The hotel's code in OPERA Cloud, e.g. HRSSG" autoFocus />
        </label>
        <label className="n-check">
          <input type="checkbox" checked={prod} onChange={(e) => (setProd(e.target.checked), setConfirmId(''))} />
          <span>Production system</span>
        </label>
        {prod && (
          <div className="n-prod-warn" role="note">
            <strong>Posts to this hotel reach the live system and cannot be undone.</strong>
            <label>
              <span>Type the Hotel ID again to confirm</span>
              <input className="mono" value={confirmId} onChange={(e) => setConfirmId(e.target.value)} />
            </label>
          </div>
        )}
        {hotels.length > 0 && (
          <label>
            <span>Copy the mapping from</span>
            <select value={from} onChange={(e) => setFrom(e.target.value)}>
              {hotels.map((h) => (
                <option key={h.key} value={h.key}>
                  {h.key}
                </option>
              ))}
            </select>
          </label>
        )}
        <p className="n-dim">
          Folder: <span className="mono">hotels/{(hotelId || 'HOTELID') + (prod ? '-PRD' : '-UAT')}</span>
          <Hint text="Only the mapping files are copied: no keys or settings. Tick Production system only for the live hotel (you type the Hotel ID again to confirm)." />
        </p>
        <div style={{ display: 'flex', gap: 8 }}>
          <button type="button" className={'n-btn primary' + (prod ? ' danger' : '')} disabled={!ready || busy} onClick={save} title={busy ? 'Adding…' : hotelId === '' ? 'Type the Hotel ID first' : prod && confirmId.trim().toUpperCase() !== hotelId ? 'Type the Hotel ID again to confirm' : hotels.length > 0 && from === '' ? 'Choose the hotel to copy the mapping from' : undefined}>
            {busy ? 'Adding…' : prod ? 'Add production hotel' : 'Add hotel'}
          </button>
          <button type="button" className="n-btn" onClick={props.onCancel}>
            Cancel
          </button>
        </div>
      </section>
    </div>
  )
}

const keys: { key: string; label: string; secret: boolean }[] = [
  { key: 'OHIP_URL', label: 'OPERA Cloud address', secret: false },
  { key: 'OHIP_ENTERPRISE_ID', label: 'Enterprise ID', secret: false },
  { key: 'OHIP_SCOPE', label: 'Scope (optional)', secret: false },
  { key: 'OHIP_CLIENT_ID', label: 'Client ID', secret: true },
  { key: 'OHIP_CLIENT_SECRET', label: 'Client secret', secret: true },
  { key: 'OHIP_APP_KEY', label: 'Application key', secret: true },
]

function plainValue(env: config.EnvStatus | undefined, k: string): string {
  switch (k) {
    case 'OHIP_URL':
      return env?.url ?? ''
    case 'OHIP_ENTERPRISE_ID':
      return env?.enterpriseId ?? ''
    case 'OHIP_SCOPE':
      return env?.scope ?? ''
  }
  return ''
}

// Credentials is the selected hotel's .env: plain values shown, secrets write-only, the
// system and the paths read-only (fixed by the folder).
// Save returns to where the screen was opened (onSaved), Cancel without saving (phase 23g).
export function Credentials(props: { onSaved: () => void; onCancel: () => void }) {
  const [hotel, setHotel] = useState<ui.HotelCard>()
  const [draft, setDraft] = useState<Record<string, string>>({})
  const [test, setTest] = useState<Result>()
  const [msg, setMsg] = useState<{ kind: 'ok' | 'err'; text: string }>()
  const [busy, setBusy] = useState(false)

  const load = async () => {
    const h = await App.Hotel()
    setHotel(h)
    const d: Record<string, string> = {}
    keys.forEach((k) => (d[k.key] = k.secret ? '' : plainValue(h.env, k.key)))
    setDraft(d)
  }
  useEffect(() => {
    load().catch((e) => setMsg({ kind: 'err', text: errorText(e) }))
  }, [])

  const changes = (): Record<string, string> => {
    const out: Record<string, string> = {}
    keys.forEach(({ key, secret }) => {
      const v = (draft[key] ?? '').trim()
      if (secret ? v !== '' : v !== plainValue(hotel?.env, key)) out[key] = draft[key]
    })
    return out
  }
  const changed = Object.keys(changes()).length > 0
  const save = async () => {
    setBusy(true)
    setMsg(undefined)
    try {
      await App.SaveEnv(changes())
      setBusy(false)
      props.onSaved()
      return
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
    setBusy(false)
  }
  const runTest = async () => {
    setBusy(true)
    setTest(undefined)
    setMsg(undefined)
    try {
      setTest(await App.TestConnection())
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
    setBusy(false)
  }

  if (!hotel) return <Message msg={msg} />
  const env = hotel.env
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <h1>OHIP credentials<Hint text="This hotel's OPERA Cloud address and OHIP keys. The keys stay in the hotel's .env file; the screen only shows which ones are set." /></h1>
      <Message msg={msg} />
      {hotel.problem && <div className="n-msg err">{hotel.problem}</div>}
      {(env.problems ?? []).length > 0 && (
        <div className="n-msg err">
          {env.problems.map((p) => (
            <div key={p}>{p}</div>
          ))}
        </div>
      )}
      <section className="n-card n-form">
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8, alignItems: 'center' }}>
          <span>Hotel</span>
          <span className="mono">{hotel.hotelId}</span>
          <SystemBadge production={hotel.production} />
        </div>
        <label className="n-check" title="The system is chosen when the hotel is added. For the other system, add the hotel again on Home.">
          <input type="checkbox" checked={hotel.production} disabled />
          <span>Production system (set when the hotel was added)</span>
        </label>
        {keys.map(({ key, label, secret }) => (
          <label key={key}>
            <span>
              {label}
              {secret && <span className="n-dim">{env.set?.[key] ? ' · set' : ' · not set'}</span>}
            </span>
            <input
              className="mono"
              type={secret ? 'password' : 'text'}
              autoComplete="off"
              title={secret ? (env.set?.[key] ? 'Set: type a new value to replace it; it is never shown' : 'Not set: type the value; it is never shown again') : key === 'OHIP_URL' ? (hotel.production ? 'The OHIP address, https://…' : 'The OHIP address of the UAT system, https://….oc-test.com') : undefined}
              value={draft[key] ?? ''}
              onChange={(e) => setDraft({ ...draft, [key]: e.target.value })}
            />
          </label>
        ))}
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8 }}>
          <button type="button" className="n-btn primary" disabled={!changed || busy} onClick={save} title="Saves the keys, goes back and runs the connection test">
            Save
          </button>
          <button type="button" className="n-btn" disabled={busy} onClick={props.onCancel} title="Goes back without saving">
            Cancel
          </button>
          <button type="button" className="n-btn" disabled={busy || changed} onClick={runTest} title={changed ? 'Save first' : 'Get a token and read the business date'}>
            {busy ? 'Working…' : 'Test connection'}
          </button>
        </div>
        {test && (
          <div className={'n-msg ' + (test.exitCode === 0 ? 'ok' : 'err')}>
            {test.exitCode === 0 ? 'Connected: ' + (test.text || '').trim() : test.log[test.log.length - 1] || 'The test failed'}
          </div>
        )}
      </section>
      <section className="n-card">
        <strong>
          Files of this hotel
          <Hint text="Fixed by the hotel folder." />
        </strong>
        <dl className="n-paths">
          {(
            [
              ['.env file', hotel.paths.env],
              ['Settings', hotel.paths.settings],
              ['Mapping', hotel.paths.mapping],
              ['Catalogue', hotel.paths.catalogue || 'not loaded yet (Load OC Codes)'],
              ['Job store', hotel.paths.store],
              ['Token file', hotel.paths.tokens],
            ] as const
          ).map(([k, v]) => (
            <div key={k}>
              <dt>{k}</dt>
              <dd className="mono">{v}</dd>
            </div>
          ))}
        </dl>
      </section>
    </div>
  )
}
