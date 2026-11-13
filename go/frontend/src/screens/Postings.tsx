import { useEffect, useState } from 'react'
import { App, errorText } from '../api'
import { ui } from '../wailsjs/go/models'
import { Info } from '../components'

// Postings: the cashier and the payment method every migration posting uses (settings file,
// phase 16c). The hotel's "deposit forward" method keeps migrated money traceable. The Check of
// each utility tells whether OPERA Cloud has them, and lists the ones it has.
export function Postings() {
  const [saved, setSaved] = useState<ui.PostingSettings>()
  const [draft, setDraft] = useState<{ cashier: string; method: string; code: string; dueOut: string; defaultPm: string; stamp: string }>()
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
      setSaved(await App.SetPostingSettings({ cashierId: id, migrationPaymentMethod: draft.method, migrationTransactionCode: draft.code, dueOutRatePlanCode: draft.dueOut, defaultPaymentMethod: draft.defaultPm, v5IdKeywordType: draft.stamp } as ui.PostingSettings))
      setDraft(undefined)
      setMsg({ kind: 'ok', text: 'Saved in the settings file.' })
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
  return (
    <div className="panel">
      <div className="row" style={{ marginBottom: 12 }}>
        <h3 style={{ margin: 0 }}>
          Migration postings
          <Info text="Every migration posting (deposit ledger, and later guest and AR ledgers) goes under this OPERA Cloud cashier and payment method, so migrated money can be traced. The utilities' Check lists the cashiers and payment methods OPERA Cloud has when one is missing or unknown." />
        </h3>
        <span className={'badge ' + (draft ? 'warn' : 'ok')}>{draft ? 'editing' : 'locked'}</span>
        <span className="grow" />
        {!draft ? (
          <button className="b" onClick={() => setDraft({ cashier, method, code, dueOut, defaultPm, stamp })} disabled={!saved}>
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
      <div className="grid2">
        <label htmlFor="post-cashier">Cashier ID</label>
        <input id="post-cashier" className="mono" inputMode="numeric" disabled={!draft} value={cashier} placeholder="not set" onChange={(e) => draft && setDraft({ ...draft, cashier: e.target.value })} />
        <label htmlFor="post-method">Payment method</label>
        <input id="post-method" className="mono" disabled={!draft} value={method} placeholder="not set (the hotel's deposit forward method)" onChange={(e) => draft && setDraft({ ...draft, method: e.target.value })} />
        <label htmlFor="post-code">Transaction code (charges)</label>
        <input id="post-code" className="mono" disabled={!draft} value={code} placeholder="not set (guest-ledger charges)" onChange={(e) => draft && setDraft({ ...draft, code: e.target.value })} />
        <label
          htmlFor="post-dueout"
          title="The rate (e.g. CUTOFF, a rate plan in OPERA Cloud) of in-house stays that depart on the business date: they are posted as a day use with the V5 amount of their last night, then checked in."
        >
          Day-use rate (due-outs)
        </label>
        <input id="post-dueout" className="mono" disabled={!draft} value={dueOut} placeholder="not set (due-outs are skipped)" onChange={(e) => draft && setDraft({ ...draft, dueOut: e.target.value })} />
        <label
          htmlFor="post-defaultpm"
          title="Goes (e.g. CA) on every reservation the export has no payment method for, and in place of a card method whose card is not posted (no token, no card number), so OPERA Cloud can check the guest in."
        >
          Default payment method (reservations)
        </label>
        <input id="post-defaultpm" className="mono" disabled={!draft} value={defaultPm} placeholder="not set (a reservation without one is an error)" onChange={(e) => draft && setDraft({ ...draft, defaultPm: e.target.value })} />
        <label
          htmlFor="post-stamp"
          title="Keyword type for the V5 profile ID: an OPERA Cloud keyword type (create it first, then Load cloud lists). Every profile gets its V5 profile ID as a keyword of this type, and the duplicate search looks for it first, so a profile is found again even after it was changed in OPERA Cloud."
        >
          Keyword Type
        </label>
        <input id="post-stamp" className="mono" disabled={!draft} value={stamp} placeholder="not set (no V5 ID on the profiles)" onChange={(e) => draft && setDraft({ ...draft, stamp: e.target.value })} />
      </div>
      <div className="row" style={{ marginTop: 14 }}>
        <h3 style={{ margin: 0 }}>
          Card numbers from the export
          <Info text="A card without a token is posted with its number from the export. On a UAT host the tool always sends the industry test number of the card type instead, never a guest's card; a production host gets the real number. The number goes only into the request to OPERA Cloud: never into files, logs or the job store. Turning it on asks for the code." />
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
            <input aria-label="Code" className="mono" type="password" inputMode="numeric" autoComplete="off" value={dayCode} placeholder="code" onChange={(e) => setDayCode(e.target.value)} style={{ width: 90 }} />
            <button className="b primary" onClick={() => cards(true)}>
              Confirm
            </button>
            <button className="b" onClick={() => setDayCode(undefined)}>
              Cancel
            </button>
          </>
        )}
      </div>
    </div>
  )
}
