// The request bodies OPERA Cloud accepted (phase 33c), under Step 5 Details: "Export sent
// bodies" writes a run's bodies and audit.csv to a folder of their own (`audit --run`); the
// lookup shows one record's accepted writes in every run with each body (`audit --all --id`).
// Writes posted before the tool kept bodies are listed as "body not kept", writes sent without an
// answer recorded as "answer lost (may have reached OPERA Cloud)". Read-only: nothing is
// sent and the job store is not changed.
import { useState } from 'react'
import { App, errorText, output, Result } from '../../api'
import type { ui } from '../../wailsjs/go/models'
import { exportText, historyText, incompleteText, rowTitle, sentKinds, type AuditOut } from './sentBodiesModel'

// commandError is the reason an `audit` run gave up (its last log line).
function commandError(r: Result): string {
  const lines = r.log.filter((l) => l.trim() && !l.startsWith('warning:'))
  return lines[lines.length - 1] ?? 'audit failed (see the log)'
}

export default function SentBodies(props: { run?: string }) {
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [exported, setExported] = useState<AuditOut>()
  const [kind, setKind] = useState('')
  const [id, setId] = useState('')
  const [history, setHistory] = useState<ui.SentBodiesResult>()

  const exportRun = async () => {
    setBusy(true)
    setErr('')
    setExported(undefined)
    try {
      const r = await App.ExportSentBodies(props.run ?? '')
      const o = output<AuditOut>(r)
      if (r.exitCode !== 0 || !o) setErr(commandError(r))
      else setExported(o)
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }

  const show = async () => {
    setBusy(true)
    setErr('')
    setHistory(undefined)
    try {
      setHistory(await App.SentBodies(kind, id.trim()))
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }

  const openFolder = (dir: string) => App.OpenRunFolder(dir).catch((e) => setErr(errorText(e)))

  return (
    <div className="n-sent">
      <h3 style={{ margin: 0 }}>Sent bodies</h3>
      <div className="n-row" style={{ alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
        <button type="button" className="n-btn" disabled={busy} onClick={exportRun} title="Write every request body OPERA Cloud accepted in this run to files, with audit.csv listing them">
          Export sent bodies
        </button>
        {exported && (
          <>
            <span className="n-dim">{exportText(exported)}</span>
            <button type="button" className="n-btn" onClick={() => openFolder(exported.dir)}>
              Open folder
            </button>
          </>
        )}
      </div>
      {exported && incompleteText(exported.incompleteRuns) && <div className="n-msg">{incompleteText(exported.incompleteRuns)}</div>}

      <form
        className="n-row"
        style={{ alignItems: 'center', gap: 8, flexWrap: 'wrap' }}
        onSubmit={(e) => {
          e.preventDefault()
          if (id.trim()) show()
        }}
      >
        <select value={kind} onChange={(e) => setKind(e.target.value)} aria-label="Kind of record">
          {sentKinds.map((k) => (
            <option key={k.value} value={k.value}>
              {k.label}
            </option>
          ))}
        </select>
        <label className="n-row" style={{ alignItems: 'center', gap: 6 }} title="The record's V5 ID (profile name ID, reservation ID or block code); its update-post rows are included">
          V5 ID
          <input value={id} onChange={(e) => setId(e.target.value)} className="mono" />
        </label>
        <button type="submit" className="n-btn" disabled={busy || !id.trim()} title="Show what was sent for this record in every run, with each body">
          Show sent bodies
        </button>
      </form>
      {err && <div className="n-msg bad">{err}</div>}
      {history && (
        <div className="n-sent-list">
          <div className="n-row" style={{ alignItems: 'center', gap: 8 }}>
            <span className="n-dim">{historyText(history.rows)}</span>
            {history.rows.length > 0 && (
              <button type="button" className="n-btn" onClick={() => openFolder(history.dir)}>
                Open folder
              </button>
            )}
          </div>
          {incompleteText(history.incompleteRuns) && <div className="n-msg">{incompleteText(history.incompleteRuns)}</div>}
          {history.rows.map((r, i) =>
            r.kept ? (
              <details key={i}>
                <summary className="mono">
                  {rowTitle(r)} <span className="n-dim">{r.sentAt} · run {r.run}</span>
                </summary>
                <pre className="log" style={{ maxHeight: 360, overflow: 'auto' }}>
                  {r.body}
                </pre>
                {r.truncated && <div className="n-dim">Cut for display; the whole body is in {r.bodyFile} in the folder.</div>}
              </details>
            ) : (
              <div key={i} className="mono n-dim">
                {rowTitle(r)} · {r.sentAt} · run {r.run} · {r.bodyFile}
              </div>
            ),
          )}
        </div>
      )}
    </div>
  )
}
