import { useEffect, useState } from 'react'
import { App, errorText, failure, output, Result } from '../api'
import { ui } from '../wailsjs/go/models'
import { Info } from '../components'

// PostingField is one row of `settings check` (phase 23f): a setting checked against OPERA
// Cloud's list of values. status: ok, notInCloud, empty (not set), unread (list not read). The
// row childBuckets (phase 26a) compares the saved child buckets with OPERA Cloud's (cloud): ok,
// differs, notLoaded or unread; the Child ages section shows it, not this card.
export interface PostingField {
  key: string
  label: string
  list: string
  message: string
  status: 'ok' | 'notInCloud' | 'empty' | 'unread' | 'differs' | 'notLoaded'
  value: string
  fix?: string
  cloud?: number[][]
}

// postingFields reads the check's rows; none when it did not run or stopped (exit 2).
export function postingFields(r: Result | undefined): PostingField[] {
  if (!r || r.exitCode === 2) return []
  return output<PostingField[]>(r) ?? []
}

const tone: Record<PostingField['status'], string> = { ok: 'var(--ok)', notInCloud: 'var(--error)', empty: 'var(--muted)', unread: 'var(--warn)', differs: 'var(--error)', notLoaded: 'var(--warn)' }

// Postings: the cashier and the payment method every migration posting uses (settings file,
// phase 16c). The hotel's "deposit forward" method keeps migrated money traceable. The Check of
// each utility tells whether OPERA Cloud has them, and lists the ones it has.
// check is the last `settings check` (Step 1 runs it with the connection); onSaved runs it
// again after a save. Without them the card works as before.
export function Postings(props: { check?: Result; checkErr?: string; checking?: boolean; onSaved?: () => void } = {}) {
  const [saved, setSaved] = useState<ui.PostingSettings>()
  const [draft, setDraft] = useState<{ cashier: string; method: string; code: string; dueOut: string; defaultPm: string; lang: string; stamp: string; retired: string }>()
  const [msg, setMsg] = useState<{ kind: string; text: string }>()
  // dayCode is the code box of the card-number switch; undefined = the box is closed.
  const [dayCode, setDayCode] = useState<string>()
  useEffect(() => {
    App.PostingSettings()
      .then(setSaved)
      .catch((e) => setMsg({ kind: 'err', text: errorText(e) }))
  }, [])
  const save = async () => {
    if (!draft) return
    const id = draft.cashier.trim() === '' ? 0 : Number(draft.cashier)
    if (!Number.isSafeInteger(id) || id < 0) {
      setMsg({ kind: 'err', text: 'The cashier ID is a number.' })
      return
    }
    try {
      setSaved(await App.SetPostingSettings({ cashierId: id, migrationPaymentMethod: draft.method, migrationTransactionCode: draft.code, dueOutRatePlanCode: draft.dueOut, defaultPaymentMethod: draft.defaultPm, defaultLanguage: draft.lang, v5IdKeywordType: draft.stamp, retiredRoomTypes: draft.retired.split(',') } as ui.PostingSettings))
      setDraft(undefined)
      setMsg({ kind: 'ok', text: 'Saved in the settings file.' })
      props.onSaved?.()
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
  }
  const cashier = draft ? draft.cashier : saved?.cashierId ? String(saved.cashierId) : ''
  const method = draft ? draft.method : (saved?.migrationPaymentMethod ?? '')
  const code = draft ? draft.code : (saved?.migrationTransactionCode ?? '')
  const dueOut = draft ? draft.dueOut : (saved?.dueOutRatePlanCode ?? '')
  const defaultPm = draft ? draft.defaultPm : (saved?.defaultPaymentMethod ?? '')
  const stamp = draft ? draft.stamp : (saved?.v5IdKeywordType ?? '')
  const lang = draft ? draft.lang : (saved?.defaultLanguage ?? '')
  // retired is the comma list of retired room types (phase 40l); Go trims and upper-cases it.
  const retired = draft ? draft.retired : (saved?.retiredRoomTypes ?? []).join(', ')
  // The check's line under a field; while editing it is hidden (it is about the saved value).
  const fields = postingFields(props.check)
  const checkLine = (key: string) => {
    if (draft) return null
    const f = fields.find((x) => x.key === key)
    if (!f) return null
    return (
      <div style={{ gridColumn: 2, color: tone[f.status], fontSize: 12.5, marginTop: -4 }} title={f.fix}>
        {f.message}
      </div>
    )
  }
  // The box's background tells the check's result: green in OPERA Cloud, red not in it; the
  // other states (not set, list not read) and editing keep the normal box.
  const boxBg: Partial<Record<PostingField['status'], string>> = { ok: 'var(--ok-bg)', notInCloud: 'var(--error-bg)' }
  const boxStyle = (key: string) => {
    const f = draft ? undefined : fields.find((x) => x.key === key)
    const bg = f && boxBg[f.status]
    return bg ? { background: bg, color: tone[f.status] } : undefined
  }
  const checkStopped = props.checkErr || (props.check?.exitCode === 2 ? failure(props.check) : '')
  // Card numbers: switching on asks for the day code; switching off needs none.
  const cards = async (on: boolean) => {
    try {
      setSaved(await App.SetPostCardNumbers(on, on ? (dayCode ?? '') : ''))
      setDayCode(undefined)
      setMsg({ kind: 'ok', text: on ? 'Card numbers from the export will be posted.' : 'Card numbers are off.' })
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
  }
  // sharerOwnPMSID (phase 35e): saved at once, the other posting settings as they are saved.
  const sharerPMSID = async (on: boolean) => {
    if (!saved) return
    try {
      setSaved(await App.SetPostingSettings({ ...saved, sharerOwnPMSID: on } as ui.PostingSettings))
      setMsg({ kind: 'ok', text: on ? 'Sharers are sent with their own PMSID.' : 'Sending sharers with their own PMSID is off.' })
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
  }
  return (
    <div className="panel">
      <div className="row" style={{ marginBottom: 12 }}>
        <h3 style={{ margin: 0 }}>
          Migration postings
          <Info text="Every migration posting (deposit ledger, and later guest and AR ledgers) goes under this OPERA Cloud cashier and payment method, so migrated money can be traced. Each value is checked against OPERA Cloud's lists when Step 1 connects and after a save; a value OPERA Cloud does not have is named under the field and under Needs attention. The check blocks nothing." />
        </h3>
        <span className={'badge ' + (draft ? 'warn' : 'ok')}>{draft ? 'editing' : 'locked'}</span>
        <span className="grow" />
        {!draft ? (
          <button className="b" onClick={() => setDraft({ cashier, method, code, dueOut, defaultPm, lang, stamp, retired })} disabled={!saved}>
            Edit
          </button>
        ) : (
          <>
            <button className="b primary" onClick={save}>
              Save
            </button>
            <button className="b" onClick={() => setDraft(undefined)}>
              Lock
            </button>
          </>
        )}
      </div>
      {msg && <div className={'msg ' + msg.kind}>{msg.text}</div>}
      {props.checking && <div className="msg">Checking the values against OPERA Cloud…</div>}
      {!props.checking && checkStopped && <div className="msg warn">The values could not be checked against OPERA Cloud: {checkStopped}</div>}
      <div className="grid2">
        <label htmlFor="post-cashier">Cashier ID</label>
        <input id="post-cashier" className="mono" style={boxStyle('cashierId')} inputMode="numeric" disabled={!draft} value={cashier} title="The OPERA Cloud cashier ID of every migration posting. Not set: deposit, guest and AR ledger lines are not posted." onChange={(e) => draft && setDraft({ ...draft, cashier: e.target.value })} />
        {checkLine('cashierId')}
        <label htmlFor="post-method">Deposit Payment Forward</label>
        <input id="post-method" className="mono" style={boxStyle('migrationPaymentMethod')} disabled={!draft} value={method} title="The hotel's deposit forward payment method. Not set: deposits and guest-ledger credits are not posted." onChange={(e) => draft && setDraft({ ...draft, method: e.target.value })} />
        {checkLine('migrationPaymentMethod')}
        <label htmlFor="post-code">Transaction code (charges)</label>
        <input id="post-code" className="mono" style={boxStyle('migrationTransactionCode')} disabled={!draft} value={code} title="The transaction code of guest-ledger charges. Not set: guest-ledger charges are not posted." onChange={(e) => draft && setDraft({ ...draft, code: e.target.value })} />
        {checkLine('migrationTransactionCode')}
        <label
          htmlFor="post-dueout"
          title="The rate (e.g. CUTOFF, a rate plan in OPERA Cloud) of in-house stays that depart on the business date: they are posted as a day use with the V5 amount of their last night, then checked in."
        >
          Day-use rate (due-outs)
        </label>
        <input id="post-dueout" className="mono" style={boxStyle('dueOutRatePlanCode')} disabled={!draft} value={dueOut} title="Not set: in-house stays departing on the business date are skipped." onChange={(e) => draft && setDraft({ ...draft, dueOut: e.target.value })} />
        {checkLine('dueOutRatePlanCode')}
        <label
          htmlFor="post-defaultpm"
          title="Goes (e.g. CA) on every reservation the export has no payment method for, and in place of a card method whose card is not posted (no token, no card number), so OPERA Cloud can check the guest in."
        >
          Default payment method (reservations)
        </label>
        <input id="post-defaultpm" className="mono" style={boxStyle('defaultPaymentMethod')} disabled={!draft} value={defaultPm} title="Not set: a reservation without a payment method, or whose card is not posted, is an error." onChange={(e) => draft && setDraft({ ...draft, defaultPm: e.target.value })} />
        {checkLine('defaultPaymentMethod')}
        <label
          htmlFor="post-lang"
          title="An OPERA Cloud language code (e.g. E). Goes on every profile whose language or address language is empty in V5, with a warning; OPERA Cloud refuses a profile without one. A language set in V5 is mapped as before and never replaced. Not set: such a profile is an error and is not posted."
        >
          Default language (profiles)
        </label>
        <input id="post-lang" className="mono" style={boxStyle('defaultLanguage')} disabled={!draft} value={lang} title="Not set: a profile whose language or address language is empty in V5 is an error." onChange={(e) => draft && setDraft({ ...draft, lang: e.target.value })} />
        {checkLine('defaultLanguage')}
        <label
          htmlFor="post-stamp"
          title="Keyword type for the V5 profile ID: an OPERA Cloud keyword type (create it first, then Load OC Codes). Every profile gets its V5 profile ID as a keyword of this type, and the duplicate search looks for it first, so a profile is found again even after it was changed in OPERA Cloud."
        >
          Keyword Type
        </label>
        <input id="post-stamp" className="mono" style={boxStyle('v5IdKeywordType')} disabled={!draft} value={stamp} title="Not set: profiles get no V5 ID keyword." onChange={(e) => draft && setDraft({ ...draft, stamp: e.target.value })} />
        {checkLine('v5IdKeywordType')}
        <label
          htmlFor="post-retired"
          title="V5 room types this hotel no longer sells, separated by commas (e.g. GDN, DV). The rates leave them out with a warning, and a rate detail with only retired room types is left out whole. Each hotel has its own list. A room type OPERA Cloud still has, or that the room type mapping maps, is refused at Save."
        >
          Retired room types
        </label>
        <input id="post-retired" className="mono" disabled={!draft} value={retired} title="Not set: every room type is migrated in the rates." onChange={(e) => draft && setDraft({ ...draft, retired: e.target.value })} />
      </div>
      <div className="row" style={{ marginTop: 14 }}>
        <h3 style={{ margin: 0 }}>
          Card numbers from the export
          <Info text="A card without a token is posted with its number from the export. On a UAT host the tool always sends the industry test number of the card type instead, never a guest's card; a production host gets the real number. A masked or last-4 value from the export is sent as is, also on UAT; such a card cannot be charged. The number goes only into the request to OPERA Cloud: never into files, logs or the job store. Turning it on asks for the code." />
        </h3>
        <span className={'badge ' + (saved?.postCardNumbers ? 'warn' : 'ok')}>{saved?.postCardNumbers ? 'on' : 'off'}</span>
        <span className="grow" />
        {saved?.postCardNumbers ? (
          <button className="b" onClick={() => cards(false)}>
            Turn off
          </button>
        ) : dayCode === undefined ? (
          <button className="b" onClick={() => setDayCode('')} disabled={!saved}>
            Turn on
          </button>
        ) : (
          <>
            <label className="field">
              <span className="field-label">Code</span>
              <input className="mono" type="password" inputMode="numeric" autoComplete="off" value={dayCode} title="The code that turns card numbers on" onChange={(e) => setDayCode(e.target.value)} style={{ width: 90 }} />
            </label>
            <button className="b primary" onClick={() => cards(true)}>
              Confirm
            </button>
            <button className="b" onClick={() => setDayCode(undefined)}>
              Cancel
            </button>
          </>
        )}
      </div>
      <div className="row" style={{ marginTop: 14 }}>
        <h3 style={{ margin: 0 }}>
          Send sharers with their own PMSID
          <Info text="An OXI export can copy the main leg's PMSID onto each sharer. OPERA Cloud finds a migrated reservation by its PMSID, so such a sharer cannot be posted with it. On: the sharer is sent with its own reservation ID as PMSID (one warning per run). Off: each such reservation is an error and is not posted." />
        </h3>
        <span className={'badge ' + (saved?.sharerOwnPMSID ? 'warn' : 'ok')}>{saved?.sharerOwnPMSID ? 'on' : 'off'}</span>
        <span className="grow" />
        <button className="b" onClick={() => void sharerPMSID(!saved?.sharerOwnPMSID)} disabled={!saved || !!draft}>
          {saved?.sharerOwnPMSID ? 'Turn off' : 'Turn on'}
        </button>
      </div>
    </div>
  )
}
