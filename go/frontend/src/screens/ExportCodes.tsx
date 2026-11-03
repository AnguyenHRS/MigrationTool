import { useMemo, useState } from 'react'
import { addAsIs, addCodes, Doc } from './mappingModel'

// ExportCode is one V5 code an export uses for a mapping file (oxi2ohip mapping codes).
export interface ExportCode {
  cloud: string // what it resolves to now; "" when it does not resolve
  code: string
  count: number
  rule: string // how: explicit, sameCode, asIs, default; "" when it does not resolve
}

// How a code goes through when the file does not list it: these pass validation without a
// mapping, so they were easy to miss (SILVER went to a level of another type, 2026-10-23).
const ruleLabel: Record<string, string> = {
  sameCode: 'same code in OPERA Cloud',
  asIs: 'file disabled',
  default: 'default value',
}

// The V5 codes the chosen export uses for this mapping file, with what each becomes now. Ticked
// codes can be added under one OPERA Cloud code, or each under the cloud code of the same name.
export default function ExportCodes(props: {
  codes: ExportCode[]
  folder: string
  draft: Doc
  readOnly: boolean
  target: string
  setTarget: (c: string) => void
  onChange: (d: Doc, note?: string) => void
  catalogueLoaded: boolean
  known: Set<string> // the file's OPERA Cloud list; a code outside it is marked Not found
}) {
  const { draft, readOnly } = props
  const [onlyUnlisted, setOnlyUnlisted] = useState(true)
  const [picked, setPicked] = useState<Set<string>>(new Set())
  // A code counts as mapped once the draft holds it (an edit since loading counts too).
  const inDraft = useMemo(() => {
    const m = new Map<string, string>()
    draft.collection.forEach((e) => e.v5.forEach((c) => m.set(c, e.cloud)))
    return m
  }, [draft])
  const now = (c: ExportCode) => inDraft.get(c.code) ?? c.cloud
  const listed = (c: ExportCode) => inDraft.has(c.code)
  const shown = props.codes.filter((c) => !onlyUnlisted || !listed(c))
  const unmapped = props.codes.filter((c) => !now(c)).length
  const unlisted = props.codes.filter((c) => !listed(c)).length
  const toggle = (c: string) => {
    const s = new Set(picked)
    s.has(c) ? s.delete(c) : s.add(c)
    setPicked(s)
  }
  const done = (doc: Doc, skipped: string[], what: string) => {
    props.onChange(doc, `${picked.size - skipped.length} V5 codes ${what}` + (skipped.length ? `; already mapped, skipped: ${skipped.join(', ')}` : ''))
    setPicked(new Set())
  }

  return (
    <div className="panel">
      <h3>
        <span className="tag v5">V5</span> codes in the export for this file{' '}
        <span className="sub">
          ({props.codes.length} codes, {unlisted} not in this file, {unmapped} of them not resolved, from <span className="mono">{props.folder}</span>)
        </span>
      </h3>
      {props.codes.length === 0 ? (
        <p className="sub" style={{ margin: 0 }}>
          The export uses no code of this file.
        </p>
      ) : (
        <>
          <div className="row" style={{ marginBottom: 8 }}>
            <label className="check">
              <input type="checkbox" checked={onlyUnlisted} onChange={(e) => setOnlyUnlisted(e.target.checked)} />
              only codes not in this file
            </label>
            <button className="b" onClick={() => setPicked(new Set(shown.filter((c) => !now(c)).map((c) => c.code)))} disabled={!shown.some((c) => !now(c))}>
              Tick all not resolved
            </button>
            <button className="b" onClick={() => setPicked(new Set(shown.filter((c) => !listed(c)).map((c) => c.code)))} disabled={!shown.some((c) => !listed(c))}>
              Tick all not in this file
            </button>
            <span className="grow" />
            <span className="tag cloud">OPERA Cloud</span>
            <input className="mono" list="cloud-codes" placeholder="OC Code" value={props.target} onChange={(e) => props.setTarget(e.target.value)} style={{ width: 200 }} disabled={readOnly} />
            <button
              className="b primary"
              disabled={readOnly || !picked.size || !props.target.trim()}
              onClick={() => {
                const r = addCodes(draft, [...picked], props.target)
                done(r.doc, r.skipped, 'mapped to ' + props.target.trim())
              }}
            >
              Map {picked.size} to it
            </button>
            <button
              className="b"
              title="each V5 code under the OPERA Cloud code of the same name"
              disabled={readOnly || !picked.size}
              onClick={() => {
                const r = addAsIs(draft, [...picked])
                done(r.doc, r.skipped, 'mapped as the same OPERA Cloud code')
              }}
            >
              Map {picked.size} as is
            </button>
          </div>
          {!props.catalogueLoaded && unmapped > 0 && (
            <p className="sub" style={{ margin: '0 0 8px' }}>
              "Not mapped" is offline: a code that also exists in OPERA Cloud under the same name still goes through. Load OPERA Cloud codes to check.
            </p>
          )}
          <div className="tablewrap">
            <table className="maptable">
              <thead>
                <tr>
                  <th style={{ width: 30 }} />
                  <th className="v5head">V5 code</th>
                  <th>used</th>
                  <th className="ochead">OC Code</th>
                </tr>
              </thead>
              <tbody>
                {shown.map((c) => (
                  <tr key={c.code} className={picked.has(c.code) ? 'picked' : ''}>
                    <td>
                      <input type="checkbox" checked={picked.has(c.code)} onChange={() => toggle(c.code)} disabled={listed(c)} />
                    </td>
                    <td>
                      <span className="code v5">{c.code}</span>
                    </td>
                    <td>{c.count}×</td>
                    <td>
                      {!now(c) ? (
                        <span className="badge err">not mapped</span>
                      ) : props.catalogueLoaded && !props.known.has(now(c)) ? (
                        <>
                          <span className="code notfound" title={`${now(c)} is not in the OPERA Cloud list; map it to an OC Code`}>
                            {now(c)}
                          </span>{' '}
                          <span className="badge warn">Not found</span>
                        </>
                      ) : (
                        <span className="code cloud">{now(c)}</span>
                      )}
                      {!listed(c) && ruleLabel[c.rule] && (
                        <span className="badge warn" title="not in this mapping file; it goes through by this rule. Map it explicitly if OPERA Cloud needs another code" style={{ marginLeft: 6 }}>
                          {ruleLabel[c.rule]}
                        </span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
    </div>
  )
}
