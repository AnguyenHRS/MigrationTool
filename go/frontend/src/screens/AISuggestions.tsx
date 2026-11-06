import { tools } from '../wailsjs/go/models'
import { Info } from '../components'

const acceptHelp = 'Accept puts them into this file; press Save to keep them.'

// AISuggestions shows the assistant's mapping suggestions for the open file (phase 10b). Accept
// puts a suggestion into the draft (the file changes only on Save); Reject drops it. Either way
// it leaves the list.
export default function AISuggestions(props: {
  proposals: tools.Proposal[]
  current: Map<string, string> // V5 code -> its OPERA Cloud code in the draft
  known: Set<string> // the file's cloud codes ("" set = no cloud list)
  readOnly: boolean
  onAccept: (p: tools.Proposal[]) => void
  onReject: (p: tools.Proposal[]) => void
}) {
  const { proposals } = props
  if (proposals.length === 0) return null
  return (
    <div className="panel ai-suggest">
      <div className="row" style={{ marginBottom: 6 }}>
        <h3 style={{ margin: 0 }}>
          ✦ AI suggestions ({proposals.length})
          <Info text={acceptHelp} />
        </h3>
        <span className="grow" />
        {!props.readOnly && (
          <>
            <button className="b primary" onClick={() => props.onAccept(proposals)} title={acceptHelp}>
              Accept all
            </button>
            <button className="b" onClick={() => props.onReject(proposals)}>
              Reject all
            </button>
          </>
        )}
      </div>
      <div className="tablewrap">
        <table>
          <thead>
            <tr>
              <th className="v5head">V5 code</th>
              <th>now</th>
              <th style={{ width: 30 }} />
              <th className="ochead">OC Code</th>
              <th>why</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {proposals.map((p) => {
              const missing = props.known.size > 0 && !props.known.has(p.cloud)
              const now = props.current.get(p.v5)
              return (
                <tr key={p.v5}>
                  <td className="mono">{p.v5}</td>
                  <td className="mono sub">{now ?? 'not in file'}</td>
                  <td>→</td>
                  <td className="mono">
                    {p.cloud} {missing && <span className="badge warn">Not found</span>}
                  </td>
                  <td>{p.reason}</td>
                  <td style={{ whiteSpace: 'nowrap' }}>
                    {!props.readOnly && (
                      <>
                        <button className="b small" onClick={() => props.onAccept([p])} disabled={now === p.cloud} title={acceptHelp}>
                          Accept
                        </button>{' '}
                        <button className="b small" onClick={() => props.onReject([p])}>
                          Reject
                        </button>
                      </>
                    )}
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
    </div>
  )
}
