import { useEffect, useMemo, useState } from 'react'
import { App } from '../api'
import { catalogue } from '../wailsjs/go/models'
import { Info } from '../components'
import { ExportCode } from './ExportCodes'
import { Doc, removeV5, setCloud } from './mappingModel'

export const pairFile = 'HotelPreferencesPairMapping.json'
const groupFile = 'HotelPreferencesGroupMapping.json'
const codeFile = 'HotelPreferencesMapping.json'

const split = (p: string): [string, string] => {
  const i = p.indexOf('|')
  return i < 0 ? [p, ''] : [p.slice(0, i), p.slice(i + 1)]
}
const join = (a: string, b: string) => a.trim() + '|' + b.trim()

// A pair file keeps no OPERA Cloud key without V5 pairs: a removed or moved pair leaves none behind.
const prune = (d: Doc): Doc => ({ ...d, collection: d.collection.filter((e) => e.v5.length > 0) }) as Doc

// Preferences in another group (HotelPreferencesPairMapping, decisions.md 2026-10-23): a V5
// preference, type and code, sent to an OPERA Cloud group and code other than its V5 type gives.
// Keys are "GROUP|CODE", values "TYPE|CODE"; every other preference follows the group file (V5
// type) and the code file. cloud is the cloud preferences as "GROUP|CODE" items.
export default function MappingPairs(props: {
  draft: Doc
  cloud: catalogue.Item[]
  readOnly: boolean
  onChange: (d: Doc, note?: string) => void
  exported?: Record<string, ExportCode[]> // every file's export codes, when an export is loaded
}) {
  const { draft, cloud, readOnly } = props
  const known = useMemo(() => new Set(cloud.map((c) => c.code)), [cloud])
  const groups = useMemo(() => [...new Set(cloud.map((c) => c.group ?? split(c.code)[0]))].sort(), [cloud])
  const codesOf = (group: string) => cloud.filter((c) => split(c.code)[0] === group).map((c) => ({ code: split(c.code)[1], description: c.description }))
  const groupsHolding = (code: string) => cloud.filter((c) => split(c.code)[1] === code).map((c) => split(c.code)[0])

  // The V5 type -> group mapping, for suggestions and the group a new pair starts with.
  const [typeGroups, setTypeGroups] = useState<Map<string, string>>(new Map())
  useEffect(() => {
    App.ReadMapping(groupFile)
      .then((d) => setTypeGroups(new Map((d.doc?.collection ?? []).flatMap((e) => e.v5.map((t) => [t, e.cloud] as [string, string])))))
      .catch(() => setTypeGroups(new Map()))
  }, [])

  const rows = useMemo(() => draft.collection.flatMap((e) => e.v5.map((v) => ({ v5: v, cloud: e.cloud }))).sort((a, b) => a.v5.localeCompare(b.v5)), [draft])
  const count = new Map<string, number>()
  rows.forEach((r) => count.set(r.v5, (count.get(r.v5) ?? 0) + 1))

  const move = (v5: string, from: string, to: string) => {
    if (to === from) return
    props.onChange(prune(setCloud(removeV5(draft, v5, from), [v5], to)), `${v5} now goes to ${to}`)
  }

  // Where an export pair goes without a pair entry: the group of its V5 type and the mapped code.
  const exported = props.exported
  const resolved = (file: string, code: string) => exported?.[file]?.find((c) => c.code === code)?.cloud ?? ''
  const fromExport = useMemo(() => {
    if (!exported) return undefined
    const listed = new Set(rows.map((r) => r.v5))
    return (exported[pairFile] ?? [])
      .filter((c) => !listed.has(c.code))
      .map((c) => {
        const [type, code] = split(c.code)
        const group = resolved(groupFile, type)
        const oc = resolved(codeFile, code)
        const now = group && oc ? join(group, oc) : ''
        const wrong = !!now && cloud.length > 0 && !known.has(now)
        return { pair: c.code, count: c.count, type, code, group, oc, now, wrong }
      })
      .sort((a, b) => Number(b.wrong) - Number(a.wrong) || a.pair.localeCompare(b.pair))
  }, [exported, rows, cloud, known])

  const [nType, setNType] = useState('')
  const [nCode, setNCode] = useState('')
  const [nGroup, setNGroup] = useState('')
  const [nOC, setNOC] = useState('')
  const add = (type: string, code: string, group: string, oc: string) => {
    const v5 = join(type, code)
    props.onChange(prune(setCloud(draft, [v5], join(group, oc))), `${v5} now goes to ${join(group, oc)}`)
  }

  return (
    <>
      <div className="tablewrap">
        <table>
          <thead>
            <tr>
              <th className="v5head">
                V5 type
                <Info text="A V5 preference (type and code) sent to an OPERA Cloud group and code other than its V5 type gives. Every other preference follows HotelPreferencesGroupMapping (V5 type → group), HotelPreferencesToGroupMapping (a V5 code that changes group) and HotelPreferencesMapping (code). Saving also writes the group change of each code to HotelPreferencesToGroupMapping." />
              </th>
              <th className="v5head">V5 code</th>
              <th style={{ width: 40 }} />
              <th className="ochead">OC Group</th>
              <th className="ochead">OC Code</th>
              <th style={{ width: 40 }} />
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => {
              const [type, code] = split(r.v5)
              const [group, oc] = split(r.cloud)
              const missing = cloud.length > 0 && !known.has(r.cloud)
              return (
                <tr key={r.v5 + '>' + r.cloud}>
                  <td className="mono">{type}</td>
                  <td className="mono">
                    {code} {(count.get(r.v5) ?? 0) > 1 && <span className="badge err">conflict</span>}
                  </td>
                  <td className="arrow">→</td>
                  <td>
                    <select value={group} disabled={readOnly} onChange={(e) => move(r.v5, r.cloud, join(e.target.value, oc))}>
                      {!groups.includes(group) && <option value={group}>{group || '(none)'}</option>}
                      {groups.map((g) => (
                        <option key={g} value={g}>
                          {g}
                        </option>
                      ))}
                    </select>
                  </td>
                  <td>
                    <PairCode group={group} value={oc} missing={missing} codes={codesOf(group)} readOnly={readOnly} onCommit={(c) => move(r.v5, r.cloud, join(group, c))} />
                  </td>
                  <td>
                    {!readOnly && (
                      <button className="b" title="remove this pair" onClick={() => props.onChange(prune(removeV5(draft, r.v5, r.cloud)), `${r.v5} removed`)}>
                        ×
                      </button>
                    )}
                  </td>
                </tr>
              )
            })}
            {rows.length === 0 && (
              <tr>
                <td colSpan={6} className="sub">
                  No pairs yet: every preference goes to the group of its V5 type.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>

      {!readOnly && (
        <div className="row" style={{ marginTop: 10 }}>
          <span className="tag v5">V5</span>
          <span className="field-label">V5 type</span>
          <input
            className="mono"
            list="pair-types"
            aria-label="V5 type"
            value={nType}
            style={{ width: 110 }}
            onChange={(e) => {
              setNType(e.target.value)
              const g = typeGroups.get(e.target.value.trim())
              if (g && !nGroup) setNGroup(g)
            }}
          />
          <span className="field-label">V5 code</span>
          <input className="mono" aria-label="V5 code" value={nCode} style={{ width: 110 }} onChange={(e) => setNCode(e.target.value)} />
          <span className="arrow">→</span>
          <select value={nGroup} onChange={(e) => setNGroup(e.target.value)}>
            <option value="">OC Group</option>
            {groups.map((g) => (
              <option key={g} value={g}>
                {g}
              </option>
            ))}
          </select>
          <span className="field-label">OC Code</span>
          <input className="mono" list="pair-new-codes" aria-label="OC Code" value={nOC} style={{ width: 120 }} onChange={(e) => setNOC(e.target.value)} />
          <datalist id="pair-new-codes">
            {codesOf(nGroup).map((c) => (
              <option key={c.code} value={c.code}>
                {c.description}
              </option>
            ))}
          </datalist>
          <datalist id="pair-types">
            {[...typeGroups.keys()].sort().map((t) => (
              <option key={t} value={t}>
                {typeGroups.get(t)}
              </option>
            ))}
          </datalist>
          <button
            className="b primary"
            disabled={!nType.trim() || !nCode.trim() || !nGroup || !nOC.trim()}
            onClick={() => {
              add(nType, nCode, nGroup, nOC)
              setNType('')
              setNCode('')
              setNGroup('')
              setNOC('')
            }}
          >
            Map pair
          </button>
        </div>
      )}

      {fromExport && (
        <div className="panel" style={{ marginTop: 12 }}>
          <h3 style={{ marginTop: 0 }}>
            From the export: pairs not in this file ({fromExport.length}) {fromExport.some((p) => p.wrong) && <span className="badge err">{fromExport.filter((p) => p.wrong).length} Wrong group</span>}
          </h3>
          {fromExport.length === 0 ? (
            <div className="sub">Every preference pair of the export is in this file.</div>
          ) : (
            <div className="tablewrap">
              <table>
                <thead>
                  <tr>
                    <th className="v5head">V5 type|code</th>
                    <th>used</th>
                    <th>goes now to</th>
                    <th />
                  </tr>
                </thead>
                <tbody>
                  {fromExport.map((p) => {
                    const holding = p.oc ? groupsHolding(p.oc) : []
                    const group = p.wrong && holding.length ? holding[0] : p.group
                    return (
                      <tr key={p.pair}>
                        <td className="mono">{p.pair}</td>
                        <td>{p.count}</td>
                        <td>
                          {p.now ? <span className="mono">{p.now}</span> : <span className="sub">no group or code mapping</span>}{' '}
                          {p.wrong && (
                            <span className="badge err" title="the group of the V5 type does not hold this OPERA Cloud code">
                              Wrong group{holding.length ? ` (${p.oc} is in ${holding.join(', ')})` : ''}
                            </span>
                          )}
                        </td>
                        <td>
                          {!readOnly && (
                            <button
                              className="b"
                              disabled={!group || !p.oc}
                              title={group && p.oc ? `map ${p.pair} → ${join(group, p.oc)}; change it in the table` : 'map the type and the code first'}
                              onClick={() => add(p.type, p.code, group, p.oc)}
                            >
                              Map
                            </button>
                          )}
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}
    </>
  )
}

// PairCode edits a pair's OPERA Cloud code, offering the codes of its group; applied on Enter or
// when leaving the field. A pair missing from the cloud shows an empty yellow field to pick a code
// in (as the By V5 code view); leaving it empty keeps the old code.
function PairCode(p: { group: string; value: string; missing: boolean; codes: { code: string; description: string }[]; readOnly: boolean; onCommit: (c: string) => void }) {
  const shown = p.missing ? '' : p.value
  const [v, setV] = useState(shown)
  useEffect(() => setV(shown), [shown])
  const id = 'pair-codes-' + p.group.replace(/\W/g, '_')
  const commit = () => {
    if (v.trim() && v.trim() !== p.value) p.onCommit(v.trim())
    else setV(shown)
  }
  return (
    <>
      <input
        className={'mono code-input' + (p.missing ? ' missing' : '')}
        list={id}
        value={v}
        title={p.missing ? `The file has ${p.group}|${p.value}, which is not in the OPERA Cloud preferences; pick an OC Code of ${p.group}` : 'The OPERA Cloud code (OC Code)'}
        disabled={p.readOnly}
        onChange={(e) => setV(e.target.value)}
        onBlur={commit}
        onKeyDown={(e) => e.key === 'Enter' && commit()}
      />
      <datalist id={id}>
        {p.codes.map((c) => (
          <option key={c.code} value={c.code}>
            {c.description}
          </option>
        ))}
      </datalist>
    </>
  )
}
