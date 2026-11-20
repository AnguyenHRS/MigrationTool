import { useEffect, useMemo, useState } from 'react'
import { catalogue } from '../wailsjs/go/models'
import { Field } from '../components'
import { addCodes, Doc, parseCodes, rows, setCloud } from './mappingModel'

const page = 200

// One row per code of the V5 export and the OPERA Cloud code it is sent as. Rows can
// be ticked and given one cloud code together; many codes can be pasted at once.
export default function MappingByV5(props: {
  draft: Doc
  cloud: catalogue.Item[]
  readOnly: boolean
  target: string
  setTarget: (c: string) => void
  onChange: (d: Doc, note?: string) => void
  inExport?: { code: string; count: number }[] // the export's V5 codes for this file, when loaded
}) {
  const { draft, cloud, readOnly } = props
  const exportCount = useMemo(() => new Map((props.inExport ?? []).map((c) => [c.code, c.count])), [props.inExport])
  const [q, setQ] = useState('')
  const [filter, setFilter] = useState<'all' | 'conflict' | 'unknown'>('all')
  const [limit, setLimit] = useState(page)
  const [picked, setPicked] = useState<Set<string>>(new Set())
  const [paste, setPaste] = useState('')
  const inCloud = useMemo(() => new Set(cloud.map((c) => c.code)), [cloud])
  const all = useMemo(() => rows(draft), [draft])
  const shown = useMemo(() => {
    const ql = q.toLowerCase()
    return all.filter(
      (r) =>
        (!ql || r.v5.toLowerCase().includes(ql) || r.cloud.toLowerCase().includes(ql)) &&
        (filter === 'all' || (filter === 'conflict' && r.conflict) || (filter === 'unknown' && cloud.length > 0 && !inCloud.has(r.cloud))),
    )
  }, [all, q, filter, inCloud, cloud.length])

  const toggle = (v5: string) => {
    const s = new Set(picked)
    s.has(v5) ? s.delete(v5) : s.add(v5)
    setPicked(s)
  }
  const pickShown = () => setPicked(new Set(shown.map((r) => r.v5)))
  const applyBulk = () => {
    if (!props.target.trim() || !picked.size) return
    props.onChange(setCloud(draft, [...picked], props.target), `${picked.size} V5 codes now go to ${props.target.trim()}`)
    setPicked(new Set())
  }
  const addPasted = () => {
    const codes = parseCodes(paste)
    if (!codes.length || !props.target.trim()) return
    const { doc, skipped } = addCodes(draft, codes, props.target)
    props.onChange(doc, `${codes.length - skipped.length} V5 codes mapped to ${props.target.trim()}` + (skipped.length ? `; already mapped, skipped: ${skipped.join(', ')}` : ''))
    setPaste('')
  }

  return (
    <>
      <div className="bulk">
        <div className="row">
          <span className="tag cloud">OPERA Cloud</span>
          <span className="field-label">OC Code</span>
          <input
            className="mono"
            list="cloud-codes"
            aria-label="OC Code"
            title={readOnly ? 'Read-only: make a working copy first' : 'The OPERA Cloud code for the ticked V5 codes'}
            value={props.target}
            onChange={(e) => props.setTarget(e.target.value)}
            style={{ width: 260 }}
          />
          <button className="b primary" disabled={readOnly || !picked.size || !props.target.trim()} onClick={applyBulk}>
            Set for {picked.size} ticked V5 code{picked.size === 1 ? '' : 's'}
          </button>
          {picked.size > 0 && (
            <button className="b" onClick={() => setPicked(new Set())}>
              Untick all
            </button>
          )}
        </div>
        <div className="row" style={{ marginTop: 8, alignItems: 'flex-start' }}>
          <span className="tag v5">V5</span>
          <span className="field-label">Paste V5 codes</span>
          <textarea
            className="mono grow"
            rows={2}
            aria-label="Paste V5 codes"
            title={readOnly ? 'Read-only: make a working copy first (banner above)' : 'V5 codes to map, one per line or separated by commas, then press Map'}
            value={paste}
            onChange={(e) => setPaste(e.target.value)}
            disabled={readOnly}
          />
          <button className="b" disabled={readOnly || !parseCodes(paste).length || !props.target.trim()} onClick={addPasted}>
            Map {parseCodes(paste).length || ''} to the OPERA Cloud code
          </button>
        </div>
      </div>

      <div className="row" style={{ margin: '12px 0 8px' }}>
        <Field label="Search" title="V5 or OPERA Cloud codes containing this text" grow>
          <input className="grow" value={q} onChange={(e) => (setQ(e.target.value), setLimit(page))} />
        </Field>
        <select value={filter} onChange={(e) => (setFilter(e.target.value as typeof filter), setLimit(page))}>
          <option value="all">All codes</option>
          <option value="conflict">Conflicts only</option>
          <option value="unknown" disabled={!cloud.length}>
            Not found
          </option>
        </select>
        <button className="b" onClick={pickShown} disabled={!shown.length}>
          Tick all {shown.length} shown
        </button>
      </div>

      <div className="tablewrap tall">
        <table className="maptable">
          <thead>
            <tr>
              <th style={{ width: 30 }} />
              <th className="v5head">V5 code</th>
              <th style={{ width: 40 }} />
              <th className="ochead">OC Code</th>
              <th>Status</th>
            </tr>
          </thead>
          <tbody>
            {shown.slice(0, limit).map((r) => (
              <tr key={r.v5 + '|' + r.cloud} className={picked.has(r.v5) ? 'picked' : ''}>
                <td>
                  <input type="checkbox" checked={picked.has(r.v5)} onChange={() => toggle(r.v5)} />
                </td>
                <td>
                  <span className="code v5">{r.v5}</span>
                  {exportCount.has(r.v5) && (
                    <span className="badge ok" style={{ marginLeft: 6 }} title={`used ${exportCount.get(r.v5)} times in the export`}>
                      in export
                    </span>
                  )}
                </td>
                <td className="arrow">→</td>
                <td>
                  <CloudField
                    value={r.cloud}
                    missing={!r.conflict && cloud.length > 0 && !inCloud.has(r.cloud)}
                    readOnly={readOnly}
                    onCommit={(c) => props.onChange(setCloud(draft, [r.v5], c), `${r.v5} now goes to ${c}`)}
                  />
                </td>
                <td>
                  {r.conflict && (
                    <span className="badge err" title="This V5 code is under two OPERA Cloud codes; set one to keep">
                      conflict
                    </span>
                  )}
                  {!r.conflict && cloud.length > 0 && !inCloud.has(r.cloud) && <span className="badge warn">Not found</span>}
                  {!r.conflict && (!cloud.length || inCloud.has(r.cloud)) && <span className="badge ok">mapped</span>}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <div className="row" style={{ marginTop: 8 }}>
        <span className="sub" style={{ margin: 0 }}>
          {Math.min(limit, shown.length)} of {shown.length} shown ({all.length} V5 codes in the file)
        </span>
        {shown.length > limit && (
          <button className="b" onClick={() => setLimit(limit + page)}>
            Show {Math.min(page, shown.length - limit)} more
          </button>
        )}
      </div>
    </>
  )
}

// CloudField edits one row's cloud code; the change is applied on Enter or when leaving the field.
// A code missing from the cloud list is not a real OPERA Cloud code (mostly the V5 code filled in
// as itself, EXPCLS1 → EXPCLS1), so the field shows empty (yellow) for the user to pick one; the
// Status column says Not found and the tooltip names the code in the file. Leaving the field
// empty keeps the file as it is, nothing is deleted.
function CloudField(p: { value: string; missing: boolean; readOnly: boolean; onCommit: (c: string) => void }) {
  const shown = p.missing ? '' : p.value
  const [v, setV] = useState(shown)
  useEffect(() => setV(shown), [shown]) // the cloud list loaded or the row changed
  const commit = () => {
    if (v.trim() && v.trim() !== p.value) p.onCommit(v.trim())
    else setV(shown)
  }
  return (
    <input
      className={'mono code-input' + (p.missing ? ' missing' : '')}
      list="cloud-codes"
      value={v}
      title={p.missing ? 'The file has ' + p.value + ', which is not in the OPERA Cloud list; pick an OC Code' : 'The OPERA Cloud code (OC Code)'}
      disabled={p.readOnly}
      onChange={(e) => setV(e.target.value)}
      onBlur={commit}
      onKeyDown={(e) => e.key === 'Enter' && (e.target as HTMLInputElement).blur()}
    />
  )
}
