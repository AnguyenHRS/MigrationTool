import { useMemo, useState } from 'react'
import { catalogue } from '../wailsjs/go/models'
import { addCloud, addCodes, conflicts, Doc, parseCodes, removeCloud, removeV5, renameCloud, setCloud } from './mappingModel'

const page = 100

// By OPERA Cloud code: one collapsed row per cloud code with the number of V5 codes sent as it,
// so a code with a hundred V5 codes (e.g. TAX-IAN) is one line until it is opened.
export default function MappingByCloud(props: {
  draft: Doc
  cloud: catalogue.Item[]
  readOnly: boolean
  onChange: (d: Doc, note?: string) => void
  inExport?: { code: string; count: number }[] // the export's V5 codes for this file, when loaded
}) {
  const { draft, cloud, readOnly } = props
  const exportCount = useMemo(() => new Map((props.inExport ?? []).map((c) => [c.code, c.count])), [props.inExport])
  const [q, setQ] = useState('')
  const [sort, setSort] = useState<'count' | 'name' | 'export'>('count')
  const [emptyOnly, setEmptyOnly] = useState(false)
  const [exportOnly, setExportOnly] = useState(false)
  const [open, setOpen] = useState<string>('')
  const [closed, setClosed] = useState<Set<string>>(new Set()) // groups closed by hand while searching
  const [limit, setLimit] = useState(page)
  const [newCloud, setNewCloud] = useState('')
  const desc = useMemo(() => new Map(cloud.map((c) => [c.code, c.description])), [cloud])
  const conf = useMemo(() => conflicts(draft), [draft])
  const list = useMemo(() => {
    const ql = q.toLowerCase()
    const used = (v5: string[]) => v5.reduce((s, c) => s + (exportCount.get(c) ?? 0), 0)
    return draft.collection
      .filter((e) => !emptyOnly || e.v5.length === 0)
      .filter((e) => !exportOnly || e.v5.some((c) => exportCount.has(c)))
      .filter((e) => !ql || e.cloud.toLowerCase().includes(ql) || e.v5.some((c) => c.toLowerCase().includes(ql)))
      .sort((a, b) => (sort === 'count' ? b.v5.length - a.v5.length : sort === 'export' ? used(b.v5) - used(a.v5) : 0) || a.cloud.localeCompare(b.cloud))
  }, [draft, q, sort, emptyOnly, exportOnly, exportCount])
  // A search that finds V5 codes opens the groups holding them (when there are few), so the
  // matching chips are seen at once; a group closed by hand stays closed until the search changes.
  const ql = q.trim().toLowerCase()
  const v5Match = (e: { v5: string[] }) => !!ql && e.v5.some((c) => c.toLowerCase().includes(ql))
  const autoOpen = !!ql && list.filter(v5Match).length <= 20

  return (
    <>
      <div className="row" style={{ margin: '0 0 8px' }}>
        <input className="grow" placeholder="Search OPERA Cloud or V5 codes" value={q} onChange={(e) => (setQ(e.target.value), setLimit(page), setClosed(new Set()))} />
        <select value={sort} onChange={(e) => setSort(e.target.value as typeof sort)}>
          <option value="count">Most V5 codes first</option>
          <option value="name">By name</option>
          {props.inExport && <option value="export">Most used in the export</option>}
        </select>
        <label className="check">
          <input type="checkbox" checked={emptyOnly} onChange={(e) => setEmptyOnly(e.target.checked)} />
          only cloud codes without V5 codes
        </label>
        {props.inExport && (
          <label className="check">
            <input type="checkbox" checked={exportOnly} onChange={(e) => setExportOnly(e.target.checked)} />
            only codes used by the export
          </label>
        )}
      </div>
      <div className="row" style={{ marginBottom: 10 }}>
        <span className="tag cloud">OPERA Cloud</span>
        <input className="mono" list="cloud-codes" placeholder="new OPERA Cloud code" value={newCloud} onChange={(e) => setNewCloud(e.target.value)} disabled={readOnly} />
        <button
          className="b"
          disabled={readOnly || !newCloud.trim()}
          onClick={() => {
            props.onChange(addCloud(draft, newCloud), `${newCloud.trim()} added`)
            setOpen(newCloud.trim())
            setNewCloud('')
          }}
        >
          Add cloud code
        </button>
      </div>
      <div className="groups">
        {list.slice(0, limit).map((e) => (
          <Group
            key={e.cloud}
            cloud={e.cloud}
            v5={e.v5}
            description={desc.get(e.cloud)}
            unknown={cloud.length > 0 && !desc.has(e.cloud)}
            conflicts={conf}
            exportCount={exportCount}
            match={ql}
            open={open === e.cloud || (autoOpen && v5Match(e) && !closed.has(e.cloud))}
            setOpen={(o) => {
              setOpen(o ? e.cloud : '')
              if (!o) setClosed(new Set(closed).add(e.cloud))
            }}
            readOnly={readOnly}
            draft={draft}
            onChange={props.onChange}
          />
        ))}
      </div>
      <div className="row" style={{ marginTop: 8 }}>
        <span className="sub" style={{ margin: 0 }}>
          {Math.min(limit, list.length)} of {list.length} OPERA Cloud codes shown
        </span>
        {list.length > limit && (
          <button className="b" onClick={() => setLimit(limit + page)}>
            Show {Math.min(page, list.length - limit)} more
          </button>
        )}
      </div>
    </>
  )
}

function Group(p: {
  cloud: string
  v5: string[]
  description?: string
  unknown: boolean
  conflicts: Set<string>
  exportCount: Map<string, number>
  match: string // the screen's search, lower case; matching V5 codes are highlighted
  open: boolean
  setOpen: (o: boolean) => void
  readOnly: boolean
  draft: Doc
  onChange: (d: Doc, note?: string) => void
}) {
  const [q, setQ] = useState('')
  const [paste, setPaste] = useState('')
  const [replaceWith, setReplaceWith] = useState('')
  const missingTip = `${p.cloud} is not in the OPERA Cloud list; pick an OC Code`
  const [removing, setRemoving] = useState(false)
  const [moveTo, setMoveTo] = useState('')
  const shown = p.v5.filter((c) => !q || c.toLowerCase().includes(q.toLowerCase()))
  const inExport = p.v5.filter((c) => p.exportCount.has(c)).length
  const isMatch = (c: string) => !!p.match && c.toLowerCase().includes(p.match)
  const matches = p.v5.filter(isMatch).length
  const add = () => {
    const codes = parseCodes(paste)
    const { doc, skipped } = addCodes(p.draft, codes, p.cloud)
    p.onChange(doc, `${codes.length - skipped.length} V5 codes mapped to ${p.cloud}` + (skipped.length ? `; already mapped, skipped: ${skipped.join(', ')}` : ''))
    setPaste('')
  }
  return (
    <div className={'group' + (p.open ? ' open' : '')}>
      <button className="group-head" onClick={() => p.setOpen(!p.open)}>
        <span className="caret">{p.open ? '▾' : '▸'}</span>
        {p.unknown ? (
          <span className="code notfound" title={missingTip}>
            Not found
          </span>
        ) : (
          <span className="code cloud">{p.cloud || '(empty)'}</span>
        )}
        <span className="sub" style={{ margin: 0 }}>
          {p.v5.length} V5 code{p.v5.length === 1 ? '' : 's'}
        </span>
        {matches > 0 && <span className="badge match">{matches} match</span>}
        {inExport > 0 && <span className="badge ok">{inExport} in export</span>}
        {p.v5.some((c) => p.conflicts.has(c)) && <span className="badge err">conflict</span>}
        <span className="sub grow" style={{ margin: 0, textAlign: 'right' }}>
          {p.description}
        </span>
      </button>
      {p.open && (
        <div className="group-body">
          {/* One grey box per OPERA Cloud code: every V5 code in it is sent as that cloud code. */}
          <div className="mapbox">
            <div className="v5box">
              <div className="caption">
                {p.unknown ? (
                  <>
                    <b>
                      {p.v5.length} V5 code{p.v5.length === 1 ? '' : 's'}
                    </b>{' '}
                    below {p.v5.length === 1 ? 'has' : 'have'} no OPERA Cloud code: pick an OC Code
                  </>
                ) : p.v5.length ? (
                  <>
                    <b>
                      {p.v5.length} V5 code{p.v5.length === 1 ? '' : 's'}
                    </b>{' '}
                    below {p.v5.length === 1 ? 'is' : 'are'} sent to OPERA Cloud as <span className="code cloud">{p.cloud || '(empty)'}</span>
                  </>
                ) : (
                  <>
                    No V5 code is sent as <span className="code cloud">{p.cloud || '(empty)'}</span> yet
                  </>
                )}
              </div>
              {p.v5.length > 12 && <input placeholder={`Search the ${p.v5.length} V5 codes`} value={q} onChange={(e) => setQ(e.target.value)} style={{ marginBottom: 8 }} />}
              <div className="chips">
                {shown.map((c) => (
                  <span
                    key={c}
                    className={'chip mono' + (p.conflicts.has(c) ? ' conflict' : p.exportCount.has(c) ? ' inexport' : '') + (isMatch(c) ? ' match' : '')}
                    title={p.conflicts.has(c) ? 'also under another OPERA Cloud code' : p.exportCount.has(c) ? `V5 code, used ${p.exportCount.get(c)} times in the export` : 'V5 code'}
                  >
                    <span className="tag v5 small">V5</span>
                    {c}
                    {/* Unmap keeps the code in the file: back under the OPERA Cloud code of the same name (the
                        default mapping); a code also under another cloud code (a conflict) just leaves this one. */}
                    {!p.readOnly && (p.cloud !== c || p.conflicts.has(c)) && (
                      <button
                        title={p.conflicts.has(c) ? `Unmap this code from ${p.cloud} (it stays under its other OPERA Cloud code)` : `Unmap this code: back to ${c} → ${c}`}
                        onClick={() =>
                          p.conflicts.has(c)
                            ? p.onChange(removeV5(p.draft, c, p.cloud), `${c} unmapped from ${p.cloud}`)
                            : p.onChange(setCloud(p.draft, [c], c), `${c} unmapped from ${p.cloud}: now ${c} → ${c}`)
                        }
                      >
                        ↩
                      </button>
                    )}
                  </span>
                ))}
                {shown.length === 0 && p.v5.length > 0 && <span className="sub">no V5 code matches</span>}
              </div>
            </div>
            <span className="arrow" aria-hidden>
              →
            </span>
            {p.unknown ? (
              // The code is not in the OPERA Cloud list, so it is not shown: an empty field asks for a
              // real one. Its V5 codes move there (merged when it exists); empty keeps the old code.
              <div className="cloudside">
                <input
                  className="mono code-input missing"
                  list="cloud-codes"
                  placeholder="Not found"
                  title={missingTip}
                  value={replaceWith}
                  onChange={(e) => setReplaceWith(e.target.value)}
                  disabled={p.readOnly}
                />
                {!p.readOnly && (
                  <button
                    className="b"
                    style={{ marginTop: 6 }}
                    disabled={!replaceWith.trim()}
                    onClick={() => p.onChange(renameCloud(p.draft, p.cloud, replaceWith), `${p.v5.length} V5 codes now go to ${replaceWith.trim()}`)}
                  >
                    Send as this OC Code
                  </button>
                )}
              </div>
            ) : (
              <div className="cloudside">
                <span className="code cloud">{p.cloud || '(empty)'}</span>
                <div className="sub">OPERA Cloud{p.description ? ': ' + p.description : ''}</div>
              </div>
            )}
          </div>
          {!p.readOnly && (
            <>
              <div className="row" style={{ marginTop: 10, alignItems: 'flex-start' }}>
                <span className="tag v5">V5</span>
                <textarea
                  className="mono grow"
                  rows={2}
                  placeholder="Paste V5 codes to send as this OPERA Cloud code (one per line, or comma separated)"
                  value={paste}
                  onChange={(e) => setPaste(e.target.value)}
                />
                <button className="b" disabled={!parseCodes(paste).length} onClick={add}>
                  Map {parseCodes(paste).length || ''}
                </button>
              </div>
              <div className="row" style={{ marginTop: 8 }}>
                <span className="grow" />
                {!removing ? (
                  <button className="b" onClick={() => setRemoving(true)}>
                    Remove cloud code…
                  </button>
                ) : (
                  <>
                    <span>move its V5 codes to</span>
                    <input className="mono" list="cloud-codes" placeholder="(drop them)" value={moveTo} onChange={(e) => setMoveTo(e.target.value)} />
                    <button
                      className="b danger"
                      onClick={() =>
                        p.onChange(
                          removeCloud(p.draft, p.cloud, moveTo),
                          moveTo.trim() ? `${p.cloud} removed; its V5 codes go to ${moveTo.trim()}` : `${p.cloud} and its ${p.v5.length} V5 codes removed`,
                        )
                      }
                    >
                      Remove
                    </button>
                    <button className="b" onClick={() => setRemoving(false)}>
                      Keep
                    </button>
                  </>
                )}
              </div>
            </>
          )}
        </div>
      )}
    </div>
  )
}
