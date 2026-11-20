// The licence block of Step 1 Connect (phase 30c): this PC's machine code with Copy (for the
// licence request), the selected hotel's licence (or why it does not open the tool) and a field
// to enter or replace the code. The code is never shown: the field is cleared after an install
// and Go never returns it.
import { useState } from 'react'
import { App, errorText } from '../../api'
import type { ui } from '../../wailsjs/go/models'
import { ClipboardSetText } from '../../wailsjs/runtime/runtime'
import { Pill } from '../parts'

// licenceLock is the reason every screen but Connect is locked ("" when the licence is open).
export function licenceLock(l: ui.LicenceState | undefined): string {
  if (!l) return 'Reading the licence…'
  return l.open ? '' : 'Licence: ' + (l.reason || 'not valid') + '. Enter the licence code on Step 1 Connect.'
}

export default function LicenceCard(props: { licence?: ui.LicenceState; onChanged: (l: ui.LicenceState) => void; disabled?: string }) {
  const l = props.licence
  const [code, setCode] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [copied, setCopied] = useState(false)
  const [replace, setReplace] = useState(false)
  const st = l?.status

  const install = async () => {
    setBusy(true)
    setErr('')
    try {
      const next = await App.InstallLicence(code)
      setCode('')
      setReplace(false)
      props.onChanged(next)
    } catch (e) {
      setErr(errorText(e))
      setCode('')
    } finally {
      setBusy(false)
    }
  }
  const copy = () =>
    ClipboardSetText(l?.machine ?? '')
      .then((ok) => {
        setCopied(ok)
        setTimeout(() => setCopied(false), 2000)
      })
      .catch(() => setCopied(false))

  const showField = !l?.open || replace
  return (
    <section className="n-card n-form" aria-label="Licence" aria-live="polite">
      <div className="n-row">
        {!l ? <Pill tone="idle">Reading…</Pill> : l.open ? <Pill tone={l.warning ? 'warn' : 'ok'}>Licensed</Pill> : <Pill tone="bad">No valid licence</Pill>}
        {st ? (
          <span>
            Licence <span className="mono">{st.id}</span> for hotel <span className="mono">{st.hotel}</span>
            {st.customer && <> ({st.customer})</>}, <span className="mono">{st.from}</span> to <span className="mono">{st.to}</span>
            {l?.open && <>, {st.daysLeft === 0 ? 'last day today' : st.daysLeft === 1 ? '1 day left' : st.daysLeft + ' days left'}</>}
          </span>
        ) : (
          <span>The tool needs a licence for this hotel on this PC.</span>
        )}
      </div>
      {l && !l.open && <div className="n-bad-text">{l.reason}</div>}
      {l?.open && l.warning && <div className="n-licence-warn">{capital(l.warning)}. Ask for a new licence and enter it here.</div>}
      <div className="n-row">
        <span className="n-dim">Machine code</span>
        <span className="mono" style={{ fontWeight: 600 }}>
          {l?.machine ?? '…'}
        </span>
        <button type="button" className="n-btn" onClick={copy} disabled={!l?.machine} title="Copy the machine code, to send it with the licence request">
          {copied ? 'Copied' : 'Copy'}
        </button>
        {l?.open && !replace && (
          <button type="button" className="n-btn" onClick={() => setReplace(true)} disabled={!!props.disabled} title={props.disabled || 'Enter a new licence code for this hotel (a renewal)'}>
            Replace licence
          </button>
        )}
      </div>
      {showField && (
        <div className="n-row">
          <input
            type="password"
            autoComplete="off"
            spellCheck={false}
            className="mono"
            style={{ flex: 1, minWidth: 260 }}
            title="Paste the licence code (V5OC1-…) you received for this hotel and this PC"
            aria-label="Licence code"
            value={code}
            onChange={(e) => setCode(e.target.value)}
            onKeyDown={(e) => e.key === 'Enter' && code.trim() && !busy && install()}
          />
          <button type="button" className="n-btn primary" onClick={install} disabled={busy || !code.trim() || !!props.disabled} title={props.disabled || 'Check the code for this hotel and this PC and save it in the hotel folder'}>
            {busy ? 'Checking…' : l?.open ? 'Replace' : 'Enter licence'}
          </button>
          {replace && (
            <button type="button" className="n-btn" onClick={() => (setReplace(false), setCode(''), setErr(''))}>
              Cancel
            </button>
          )}
        </div>
      )}
      {err && <div className="n-bad-text">{err}</div>}
    </section>
  )
}

// capital starts a sentence from Go's warning line ("the licence ends in 3 days, on …").
export function capital(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1)
}
