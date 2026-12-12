// The Settings tab (phase 41c, user 2026-11-27; cards that expand and collapse, user 2026-12-12):
// every key of the hotel's settings.json that has no other screen, each with its description as
// hover text. The cards and their settings are in settingsModel.ts. The keys of Step 1 Connect
// (Migration postings, child ages) stay on Connect and are not shown here. The card-number switch
// and the old tool database moved here from Connect (user, 2026-12-11). A switch saves at once;
// any other value opens with Edit and saves with Save. Default removes the key so the tool's
// default applies. Go reads every save back with the strict loader, so a value the commands would
// refuse is never saved: the reason is shown in the row instead. Nothing here calls OPERA Cloud.
import { useEffect, useRef, useState } from 'react'
import { App, errorText } from '../../api'
import type { ui } from '../../wailsjs/go/models'
import OldToolDb, { oldToolHelp } from '../../screens/OldToolDb'
import { Part, Pill, StepHead } from '../parts'
import CardNumbers, { cardNumbersHelp, cardNumbersLabel } from './CardNumbers'
import { SetRow, Switch, type RowMsg } from './SetRow'
import { draftOf, groups, isChanged, jsonOf, matches, matchesText, matchFields, matchLabels, parse, shown, type Def, type Section } from './settingsModel'

const sections: Section[] = ['Posting', 'Profiles and payments', 'Tool']
const oldTool = { id: 'oldtool', title: 'Old tool database', desc: "Share what is already migrated with the old tool's data.db." }
const cardIds = [...groups.map((g) => g.id), oldTool.id]

// The cards left open, kept on this computer as a Part's state is; all closed the first time, so
// the screen opens as an overview.
const openKey = 'n-set-open'
function readOpen(): string[] {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(openKey) ?? '[]')
    return Array.isArray(v) ? v.map(String) : []
  } catch {
    return []
  }
}

// EditBox is the box of a value that is not a switch.
function EditBox(props: { def: Def; draft: string; onDraft: (s: string) => void; onSave: () => void; onCancel: () => void }) {
  const { def, draft, onDraft } = props
  const k = def.kind
  const keys = (e: React.KeyboardEvent) => {
    if (e.key === 'Enter' && k.type !== 'brands') props.onSave()
    if (e.key === 'Escape') props.onCancel()
  }
  switch (k.type) {
    case 'enum':
      return (
        <select autoFocus value={draft} onChange={(e) => onDraft(e.target.value)} onKeyDown={(e) => e.key === 'Escape' && props.onCancel()} aria-label={def.label}>
          {k.options.map((o) => (
            <option key={o.label} value={o.value ?? ''}>
              {o.label}
            </option>
          ))}
        </select>
      )
    case 'brands':
      return <textarea autoFocus className="mono" rows={4} value={draft} title="One V5 card type per line as TYPE=BRAND, for example VAW=VA" onChange={(e) => onDraft(e.target.value)} onKeyDown={keys} aria-label={def.label} />
    case 'matchFields': {
      const on: string[] = (parse(draft) as string[]) ?? []
      return (
        <div className="n-setchecks" role="group" aria-label={def.label}>
          {matchFields.map((f) => {
            const must = f === 'profileType' || f === 'name'
            return (
              <label key={f} className="n-check" title={must ? 'Always used: a match never rests on other fields alone' : undefined}>
                <input
                  type="checkbox"
                  checked={must || on.includes(f)}
                  disabled={must}
                  onChange={(e) => onDraft(JSON.stringify(matchFields.filter((x) => (x === f ? e.target.checked : x === 'profileType' || x === 'name' || on.includes(x)))))}
                />
                {matchLabels[f]}
              </label>
            )
          })}
        </div>
      )
    }
    default:
      return (
        <input
          autoFocus
          className={'mono' + (k.type === 'int' ? ' short' : '')}
          inputMode={k.type === 'int' ? 'numeric' : undefined}
          value={draft}
          title={(k.type === 'text' || k.type === 'list') && k.placeholder ? 'Empty: ' + k.placeholder : undefined}
          onChange={(e) => onDraft(e.target.value)}
          onKeyDown={keys}
          aria-label={def.label}
        />
      )
  }
}

// Line is one setting. msg is the result of its last save; onClear takes it away.
function Line(props: { def: Def; row?: ui.SettingRow; busy: string; hidden: boolean; msg?: RowMsg; onClear: () => void; onSave: (key: string, json: string, remove: boolean) => Promise<boolean> }) {
  const { def, row, busy } = props
  const [draft, setDraft] = useState<string>()
  const [err, setErr] = useState('') // the typed value cannot be read; nothing was sent to Go
  // The box closes on Save and Cancel: the keyboard goes back to the Edit button.
  const edit = useRef<HTMLButtonElement>(null)
  const closed = useRef(false)
  useEffect(() => {
    if (draft === undefined && closed.current) edit.current?.focus()
    closed.current = draft !== undefined
  }, [draft])
  const value = parse(row?.value)
  const ro = def.kind.type === 'bool' ? def.kind.readOnly : undefined
  const save = async () => {
    if (draft === undefined) return
    let json: string
    try {
      json = jsonOf(def, draft)
    } catch (e) {
      setErr(errorText(e))
      return
    }
    setErr('')
    if (await props.onSave(def.key, json, false)) setDraft(undefined)
  }
  const show = (text?: string) => {
    setErr('')
    props.onClear()
    setDraft(text)
  }
  const cancel = () => show(undefined)
  const control = () => {
    if (!row) return <span className="n-setval">…</span>
    if (draft !== undefined)
      return (
        <>
          <EditBox def={def} draft={draft} onDraft={setDraft} onSave={() => void save()} onCancel={cancel} />
          <button type="button" className="n-btn primary" onClick={() => void save()} title="Save; an empty value brings back the default">
            Save
          </button>
          <button type="button" className="n-btn" onClick={cancel}>
            Cancel
          </button>
        </>
      )
    const text = shown(def, value)
    const code = def.kind.type !== 'matchFields' && !text.startsWith('Not set') && text !== 'None' // a code or a number, not words
    return (
      <>
        {def.kind.type !== 'bool' && <span className={'n-setval' + (code ? ' mono' : '')}>{text}</span>}
        {row.set && !ro && (
          <button type="button" className="n-btn" disabled={!!busy} title={busy || `Back to the default (${shown(def, parse(row.default))})`} onClick={() => void props.onSave(def.key, '', true)}>
            Default
          </button>
        )}
        {def.kind.type === 'bool' ? (
          <Switch on={!!value} label={def.label} word={ro && value ? 'Always on' : undefined} disabled={!!busy || !!ro} title={ro || busy || 'Saved at once'} onChange={(v) => void props.onSave(def.key, JSON.stringify(v), false)} />
        ) : (
          <button
            type="button"
            className="n-btn"
            disabled={!!busy}
            title={busy || 'Change this setting'}
            ref={edit}
            aria-label={'Edit ' + def.label}
            onClick={() => show(draftOf(def, value))}
          >
            Edit
          </button>
        )}
      </>
    )
  }
  return (
    <SetRow label={def.label} help={def.help} name={def.key} sub={!!def.under} changed={isChanged(row)} hidden={props.hidden} msg={err ? { kind: 'err', text: err } : props.msg}>
      {control()}
    </SetRow>
  )
}

export default function SettingsTab(props: { running?: string }) {
  const [rows, setRows] = useState<ui.SettingRow[]>()
  const [loadErr, setLoadErr] = useState('')
  const [msg, setMsg] = useState<RowMsg & { key: string }>()
  const [cardNumbers, setCardNumbers] = useState<boolean>()
  const saving = useRef(false)
  // Read when the tab opens: other screens change settings.json too.
  useEffect(() => {
    App.GeneralSettings()
      .then(setRows)
      .catch((e) => setLoadErr(errorText(e)))
  }, [])
  const onSave = async (key: string, json: string, remove: boolean) => {
    if (saving.current) return false // one save at a time; the controls stay enabled so the keyboard keeps its place
    saving.current = true
    try {
      setRows(await App.SetGeneralSetting(key, json, remove))
      setMsg({ key, kind: 'ok', text: remove ? 'Back to the default.' : 'Saved.' })
      return true
    } catch (e) {
      setMsg({ key, kind: 'err', text: errorText(e) })
      return false
    } finally {
      saving.current = false
    }
  }

  const [open, setOpenState] = useState(readOpen)
  const setOpen = (ids: string[]) => {
    setOpenState(ids)
    try {
      localStorage.setItem(openKey, JSON.stringify(ids))
    } catch {
      // not remembered
    }
  }
  // A search or Changed opens the cards it finds; shut holds the ones closed again by hand until
  // the next search, so the cards left open before it are not touched.
  const [search, setSearch] = useState('')
  const [onlyChanged, setOnlyChanged] = useState(false)
  const [shut, setShut] = useState<string[]>([])
  const filtering = !!search.trim() || onlyChanged
  const filter = (text: string, changed: boolean) => {
    setSearch(text)
    setOnlyChanged(changed)
    setShut([])
  }
  const isOpen = (id: string) => (filtering ? !shut.includes(id) : open.includes(id))
  const toggle = (id: string, on: boolean) => {
    if (filtering) setShut(on ? shut.filter((x) => x !== id) : [...shut, id])
    else setOpen(on ? [...open, id] : open.filter((x) => x !== id))
  }
  const all = (on: boolean) => (filtering ? setShut(on ? [] : cardIds) : setOpen(on ? cardIds : []))

  const busy = props.running ? `Wait for ${props.running} to finish, or stop it` : ''
  const byKey = new Map((rows ?? []).map((r) => [r.key, r]))
  const cards = groups.map((g) => {
    const hasNumbers = g.id === 'cards'
    const visible = new Set(g.defs.filter((d) => matches(g, d, search) && (!onlyChanged || isChanged(byKey.get(d.key)))).map((d) => d.key))
    const numbersVisible = hasNumbers && matchesText(search, g.title, cardNumbersLabel, cardNumbersHelp, 'postCardNumbers') && (!onlyChanged || !!cardNumbers)
    return {
      g,
      hasNumbers,
      visible,
      numbersVisible,
      count: g.defs.length + (hasNumbers ? 1 : 0),
      found: visible.size + (numbersVisible ? 1 : 0),
      changed: g.defs.filter((d) => isChanged(byKey.get(d.key))).length + (hasNumbers && cardNumbers ? 1 : 0),
    }
  })
  const oldToolVisible = !onlyChanged && matchesText(search, oldTool.title, oldTool.desc, oldToolHelp)
  const changed = cards.reduce((n, c) => n + c.changed, 0)
  const nothing = !oldToolVisible && cards.every((c) => c.found === 0)
  return (
    <>
      <StepHead title="Settings" hint="The hotel settings that have no other screen; Migration postings and child ages are on Step 1 Connect. A change applies from the next Check, dry run or post." />
      {loadErr && (
        <div className="n-msg err" role="alert">
          {loadErr}
        </div>
      )}
      <div className="n-setbar">
        <label>
          Search
          <input type="search" value={search} title="Shows only the settings whose name or description contains these words" onChange={(e) => filter(e.target.value, onlyChanged)} />
        </label>
        <div className="n-row" role="group" aria-label="Show">
          <button type="button" className={'n-chip' + (onlyChanged ? '' : ' on')} aria-pressed={!onlyChanged} onClick={() => filter(search, false)}>
            All settings
          </button>
          <button type="button" className={'n-chip' + (onlyChanged ? ' on' : '')} aria-pressed={onlyChanged} title="Only the settings that are not at their default" onClick={() => filter(search, true)}>
            Changed ({changed})
          </button>
        </div>
        <div className="n-row n-setall">
          <button type="button" className="n-btn" onClick={() => all(true)}>
            Expand all
          </button>
          <button type="button" className="n-btn" onClick={() => all(false)}>
            Collapse all
          </button>
        </div>
      </div>
      {nothing && (
        <div className="n-card">
          <p>{search.trim() ? `No ${onlyChanged ? 'changed ' : ''}setting matches "${search.trim()}".` : 'Every setting is at its default.'}</p>
          <button type="button" className="n-btn" onClick={() => filter('', false)}>
            Show all settings
          </button>
        </div>
      )}
      {sections.map((s) => {
        const mine = cards.filter((c) => c.g.section === s)
        const withOldTool = s === 'Tool'
        return (
          // Hidden, not removed: a card left out by the search keeps its open edits.
          <section key={s} className="n-setgroup" hidden={mine.every((c) => c.found === 0) && !(withOldTool && oldToolVisible)} aria-label={s}>
            <h2 className="n-help-kicker">{s}</h2>
            {mine.map((c) => (
              <div key={c.g.id} hidden={c.found === 0}>
                <Part
                  id={'set-' + c.g.id}
                  title={c.g.title}
                  desc={c.g.desc}
                  keep
                  noFull
                  open={isOpen(c.g.id)}
                  onToggle={(on) => toggle(c.g.id, on)}
                  actions={
                    <>
                      {c.changed > 0 && <Pill tone="warn">{c.changed} changed</Pill>}
                      <span className="n-dim">
                        {filtering && c.found < c.count ? `${c.found} of ` : ''}
                        {c.count} {c.count === 1 ? 'setting' : 'settings'}
                      </span>
                    </>
                  }
                >
                  {c.hasNumbers && <CardNumbers on={cardNumbers} onState={setCardNumbers} hidden={!c.numbersVisible} />}
                  {c.g.defs.map((d) => (
                    <SettingLine key={d.key} head={d.head && c.visible.has(d.key) ? d.head : ''}>
                      <Line def={d} row={byKey.get(d.key)} busy={busy} hidden={!c.visible.has(d.key)} msg={msg?.key === d.key ? msg : undefined} onClear={() => setMsg((m) => (m?.key === d.key ? undefined : m))} onSave={onSave} />
                    </SettingLine>
                  ))}
                </Part>
              </div>
            ))}
            {withOldTool && (
              <div hidden={!oldToolVisible}>
                <Part id="set-oldtool" title={oldTool.title} desc={oldTool.desc} hint={oldToolHelp} keep noFull open={isOpen(oldTool.id)} onToggle={(on) => toggle(oldTool.id, on)}>
                  <OldToolDb />
                </Part>
              </div>
            )}
          </section>
        )
      })}
    </>
  )
}

// SettingLine puts a small heading above a row that starts a group inside its card.
function SettingLine(props: { head: string; children: React.ReactNode }) {
  return (
    <>
      {props.head && <h3 className="n-sethead">{props.head}</h3>}
      {props.children}
    </>
  )
}
