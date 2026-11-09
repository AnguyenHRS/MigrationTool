// The dry-run and post summary parts shared by Step 4 Review and Step 5 Post.
type Counts = Record<string, number>
export interface Summary {
  problems?: { errors: number; warnings: number }
  run?: string
  out?: string
  [section: string]: unknown
}
// troubleshootPrompt hands a run to the assistant (phase 10c).
export function troubleshootPrompt(run: string, folder: string): string {
  return (
    `Troubleshoot run ${run}` +
    (folder ? ` (export folder ${folder})` : '') +
    `: read its report and problems, read the failing records (read_xml), group the problems by cause, look up OPERA error codes on docs.oracle.com if needed, ` +
    `suggest mappings with propose_mapping where a mapping would fix it, and save a troubleshooting report as troubleshoot_${run}.md with save_file. ` +
    'Then give me a short summary.'
  )
}

// SummaryPanel shows each count section of a dry-run or post summary as a small table.
export function SummaryPanel({ title, s }: { title: string; s: Summary }) {
  const sections = Object.entries(s).filter(([, v]) => v && typeof v === 'object' && !Array.isArray(v)) as [string, Counts][]
  return (
    <div className="panel">
      <h3>{title}</h3>
      {s.out && <p className="sub mono">{s.out}</p>}
      <div className="row" style={{ alignItems: 'flex-start', gap: 22 }}>
        {sections.map(([name, c]) => (
          <div key={name}>
            <b>{name}</b>
            <table>
              <tbody>
                {Object.entries(c)
                  .filter(([, n]) => typeof n === 'number')
                  .map(([k, n]) => (
                    <tr key={k}>
                      <td>{k}</td>
                      <td style={{ textAlign: 'right', color: n && ['failed', 'invalid', 'errors', 'unfinished'].includes(k) ? 'var(--error)' : undefined }}>{n}</td>
                    </tr>
                  ))}
              </tbody>
            </table>
          </div>
        ))}
      </div>
    </div>
  )
}
