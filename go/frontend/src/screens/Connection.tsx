import { useEffect, useState } from 'react'
import { App, errorText, Result } from '../api'
import { config, ui } from '../wailsjs/go/models'
import { FolderPicker, Log } from '../components'
import OldToolDb from './OldToolDb'

// Credentials are write-only: the screen only learns whether they are set (hard rule 3).
const secret = ['OHIP_CLIENT_ID', 'OHIP_CLIENT_SECRET', 'OHIP_APP_KEY']
const plain = ['OHIP_URL', 'OHIP_ENTERPRISE_ID', 'OHIP_HOTEL_ID', 'OHIP_SCOPE']

// plainValue is the current value of a plain key, as the status shows it.
function plainValue(env: config.EnvStatus | undefined, k: string): string {
  if (!env) return ''
  switch (k) {
    case 'OHIP_URL':
      return env.url
    case 'OHIP_ENTERPRISE_ID':
      return env.enterpriseId
    case 'OHIP_HOTEL_ID':
      return env.hotelId
    case 'OHIP_SCOPE':
      return env.scope
  }
  return ''
}

// Screen 1: the files every step uses and the OHIP connection in .env. Both panels are locked
// until Edit; Lock throws unsaved changes away. Credentials can be replaced but never shown.
export default function Connection() {
  const [paths, setPaths] = useState<ui.Paths>()
  const [pathDraft, setPathDraft] = useState<ui.Paths>()
  const [env, setEnv] = useState<config.EnvStatus>()
  const [envDraft, setEnvDraft] = useState<Record<string, string>>()
  const [test, setTest] = useState<Result>()
  const [msg, setMsg] = useState<{ kind: string; text: string }>()
  const [busy, setBusy] = useState(false)

  const load = async () => {
    setPaths(await App.Paths())
    setEnv(await App.EnvStatus())
  }
  useEffect(() => {
    load().catch((e) => setMsg({ kind: 'err', text: errorText(e) }))
  }, [])

  // ---- Files ----
  const savePaths = async () => {
    if (!pathDraft) return
    try {
      setPaths(await App.SetPaths(pathDraft))
      setPathDraft(undefined)
      setEnv(await App.EnvStatus())
      setMsg({ kind: 'ok', text: 'Paths saved; they are used again on the next start.' })
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
  }
  const p = pathDraft ?? paths
  const pathField = (k: keyof ui.Paths, label: string) =>
    p && (
      <>
        <span>{label}</span>
        <input className="mono" disabled={!pathDraft} value={p[k]} onChange={(e) => setPathDraft({ ...p, [k]: e.target.value } as ui.Paths)} />
      </>
    )

  // ---- .env ----
  const startEdit = () => {
    const d: Record<string, string> = {}
    plain.forEach((k) => (d[k] = plainValue(env, k)))
    secret.forEach((k) => (d[k] = ''))
    setEnvDraft(d)
    setMsg(undefined)
  }
  // Only what changed goes to SaveEnv: a plain value that differs, a credential that was typed.
  const changes = (): Record<string, string> => {
    const out: Record<string, string> = {}
    if (!envDraft) return out
    plain.forEach((k) => {
      if (envDraft[k].trim() !== plainValue(env, k)) out[k] = envDraft[k]
    })
    secret.forEach((k) => {
      if (envDraft[k].trim()) out[k] = envDraft[k]
    })
    return out
  }
  const changed = Object.keys(changes()).length > 0
  const saveEnv = async () => {
    try {
      setEnv(await App.SaveEnv(changes()))
      setEnvDraft(undefined)
      setMsg({ kind: 'ok', text: '.env saved and locked. Credentials are not shown again.' })
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
  }
  const runTest = async () => {
    setBusy(true)
    setTest(undefined)
    try {
      setTest(await App.TestConnection())
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
    setBusy(false)
  }

  return (
    <>
      <h2>Connection</h2>
      <p className="sub">The files every step uses, and the OHIP connection in .env. Press Edit to change them; credentials can be replaced but are never shown.</p>
      {msg && <div className={'msg ' + msg.kind}>{msg.text}</div>}

      <div className="panel">
        <div className="row" style={{ marginBottom: 12 }}>
          <h3 style={{ margin: 0 }}>Files</h3>
          <span className={'badge ' + (pathDraft ? 'warn' : 'ok')}>{pathDraft ? 'editing' : 'locked'}</span>
          <span className="grow" />
          {!pathDraft ? (
            <button className="b" onClick={() => paths && setPathDraft({ ...paths } as ui.Paths)}>
              Edit
            </button>
          ) : (
            <>
              <button className="b primary" onClick={savePaths}>
                Save
              </button>
              <button className="b" onClick={() => setPathDraft(undefined)}>
                Lock
              </button>
            </>
          )}
        </div>
        {p && (
          <div className="grid2">
            {pathField('env', '.env file')}
            {pathField('settings', 'Settings file')}
            {pathField('store', 'Job store')}
            {pathField('tokens', 'Token file')}
            {!pathDraft && pathField('mapping', 'Mapping folder')}
            {!pathDraft && pathField('catalogue', 'Catalogue')}
          </div>
        )}
        {pathDraft && (
          <div style={{ marginTop: 10, display: 'grid', gap: 8 }}>
            <FolderPicker label="Mapping folder" value={pathDraft.mapping} onChange={(v) => setPathDraft({ ...pathDraft, mapping: v } as ui.Paths)} />
            <FolderPicker label="Catalogue" value={pathDraft.catalogue} onChange={(v) => setPathDraft({ ...pathDraft, catalogue: v } as ui.Paths)} />
          </div>
        )}
      </div>

      <OldToolDb />

      <div className="panel">
        <div className="row" style={{ marginBottom: 12 }}>
          <h3 style={{ margin: 0 }}>OHIP connection</h3>
          {env?.exists && (env.uat ? <span className="badge ok">UAT</span> : <span className="badge err">{env.allowProduction ? 'PRODUCTION allowed' : 'not UAT: refused'}</span>)}
          <span className={'badge ' + (envDraft ? 'warn' : 'ok')}>{envDraft ? 'editing' : 'locked'}</span>
          <span className="grow" />
          {!envDraft ? (
            <button className="b" onClick={startEdit} disabled={!env}>
              Edit
            </button>
          ) : (
            <>
              <button className="b primary" onClick={saveEnv} disabled={!changed}>
                Save
              </button>
              <button className="b" onClick={() => setEnvDraft(undefined)}>
                Lock
              </button>
            </>
          )}
        </div>
        {env && !env.exists && (
          <div className="msg warn">
            No .env file at <span className="mono">{env.path}</span>. Press Edit, fill in the fields and Save to create it, or correct the .env path under Files (the app reads paths from the folder it
            was started in).
          </div>
        )}
        {env?.exists && (
          <p className="sub mono" style={{ margin: '0 0 10px' }}>
            {env.path}
          </p>
        )}
        <div className="grid2">
          {plain.map((k) => (
            <EnvField
              key={k}
              k={k}
              type="text"
              locked={!envDraft}
              value={envDraft ? envDraft[k] : plainValue(env, k)}
              hint={k === 'OHIP_SCOPE' ? 'default scope when empty' : 'not set'}
              onChange={(v) => setEnvDraft({ ...envDraft, [k]: v })}
            />
          ))}
          {secret.map((k) => (
            <EnvField
              key={k}
              k={k}
              type="password"
              locked={!envDraft}
              value={envDraft ? envDraft[k] : ''}
              hint={env?.set[k] ? (envDraft ? 'set: type to replace' : '•••••••• set') : 'not set'}
              onChange={(v) => setEnvDraft({ ...envDraft, [k]: v })}
            />
          ))}
        </div>
        {env && env.problems.length > 0 && (
          <div className="msg err">
            {env.problems.map((p) => (
              <div key={p}>{p}</div>
            ))}
          </div>
        )}
        <p className="sub" style={{ margin: '10px 0 0' }}>
          Empty credential fields keep their value. ALLOW_PRODUCTION cannot be set here.
        </p>
        <div className="row" style={{ marginTop: 12 }}>
          <button className="b primary" onClick={runTest} disabled={busy || !!envDraft}>
            {busy ? 'Testing…' : 'Test connection'}
          </button>
          {test && <span className={'badge ' + (test.exitCode === 0 ? 'ok' : 'err')}>{test.exitCode === 0 ? 'connected' : 'failed'}</span>}
          {test?.text && <span className="mono">{test.text}</span>}
        </div>
        {test && test.exitCode !== 0 && <Log lines={test.log} />}
      </div>
    </>
  )
}

function EnvField(p: { k: string; type: string; locked: boolean; value: string; hint: string; onChange: (v: string) => void }) {
  return (
    <>
      <span className="mono">{p.k}</span>
      <input type={p.type} autoComplete="off" disabled={p.locked} value={p.value} placeholder={p.hint} onChange={(e) => p.onChange(e.target.value)} />
    </>
  )
}
