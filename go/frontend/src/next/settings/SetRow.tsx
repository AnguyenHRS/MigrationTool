// The parts of a Settings row: label on the left, value and control on the right, the message of
// its last save under it. Shared by the settings of settingsModel.ts and the card-number switch.
import { Hint, Pill } from '../parts'

export interface RowMsg {
  kind: 'ok' | 'err'
  text: string
}

// name is the settings.json key, shown only in the hover text. sub: the row is indented under its
// switch. hidden: the search leaves the row out; it stays mounted, so an open edit is kept.
export function SetRow(props: { label: string; help: string; name: string; sub?: boolean; changed?: boolean; hidden?: boolean; msg?: RowMsg; children: React.ReactNode }) {
  return (
    <div className={'n-setrow' + (props.sub ? ' under' : '')} hidden={props.hidden}>
      <div className="n-setlabel">
        <span title={props.help + ' (' + props.name + ')'}>{props.label}</span>
        <Hint text={props.help} />
        {props.changed && <Pill tone="warn">changed</Pill>}
      </div>
      <div className="n-setctl">{props.children}</div>
      {props.msg && (
        <div className={'n-setmsg ' + (props.msg.kind === 'err' ? 'n-msg err' : 'ok')} role={props.msg.kind === 'err' ? 'alert' : 'status'}>
          {props.msg.text}
        </div>
      )}
    </div>
  )
}

// Switch is an on/off setting; it saves at once. The word beside it says the state, so it never
// rests on the colour alone.
export function Switch(props: { on: boolean; label: string; word?: string; title?: string; disabled?: boolean; onChange: (on: boolean) => void }) {
  return (
    <button type="button" role="switch" aria-checked={props.on} aria-label={props.label} className="n-switch" disabled={props.disabled} title={props.title} onClick={() => props.onChange(!props.on)}>
      <span>{props.word ?? (props.on ? 'On' : 'Off')}</span>
      <span className="n-switch-track" aria-hidden="true" />
    </button>
  )
}
