// CardNumbers is the card-number switch of the Settings tab (user, 2026-12-11: moved from Step 1
// Connect). Switching on asks for the day code; switching off needs none. Saved at once.
import { useEffect, useState } from 'react'
import { App, errorText } from '../../api'
import { SetRow, Switch, type RowMsg } from './SetRow'

export const cardNumbersLabel = 'Card numbers from the export'
export const cardNumbersHelp =
  "A card without a token is posted with its number from the export. On a UAT host the industry test number of the card type is sent instead, never a guest's card. The number is never written to files or logs. Turning it on asks for the day code."

// on is kept by the screen (undefined until read): it counts the changed settings with it.
export default function CardNumbers(props: { on?: boolean; onState: (on: boolean) => void; hidden?: boolean }) {
  const { on, onState } = props
  // dayCode is the code box; undefined = the box is closed.
  const [dayCode, setDayCode] = useState<string>()
  const [msg, setMsg] = useState<RowMsg>()
  useEffect(() => {
    App.PostingSettings()
      .then((s) => onState(!!s.postCardNumbers))
      .catch((e) => setMsg({ kind: 'err', text: errorText(e) }))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])
  const cards = async (v: boolean) => {
    try {
      const s = await App.SetPostCardNumbers(v, v ? (dayCode ?? '') : '')
      onState(!!s.postCardNumbers)
      setDayCode(undefined)
      setMsg({ kind: 'ok', text: v ? 'Card numbers from the export will be posted.' : 'Card numbers are off.' })
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
  }
  const close = () => {
    setMsg(undefined)
    setDayCode(undefined)
  }
  return (
    <SetRow label={cardNumbersLabel} help={cardNumbersHelp} name="postCardNumbers" changed={on} hidden={props.hidden} msg={msg}>
      {on === undefined ? (
        <span className="n-setval">…</span>
      ) : dayCode === undefined ? (
        <Switch on={on} label={cardNumbersLabel} title={on ? 'Saved at once' : 'Asks for the day code'} onChange={(v) => (v ? (setMsg(undefined), setDayCode('')) : void cards(false))} />
      ) : (
        <>
          <label className="n-setcode">
            Day code
            <input
              className="mono"
              type="password"
              inputMode="numeric"
              autoComplete="off"
              autoFocus
              value={dayCode}
              title="The day code that turns card numbers on"
              onChange={(e) => setDayCode(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && dayCode.trim()) void cards(true)
                if (e.key === 'Escape') close()
              }}
            />
          </label>
          <button type="button" className="n-btn primary" onClick={() => void cards(true)} disabled={!dayCode.trim()} title={dayCode.trim() ? 'Turn card numbers on' : 'Type the day code first'}>
            Confirm
          </button>
          <button type="button" className="n-btn" onClick={close}>
            Cancel
          </button>
        </>
      )}
    </SetRow>
  )
}
