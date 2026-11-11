// Step 4 Review (phase 20c): the post options, then the dry run made with them (App.DryRun, the
// same call as the current Post screen), its summary and "Not sent, and why" (the run's
// problems). A clean dry run opens the second half of the Post gate; Step 5 posts with the same
// options, and a Cancel reservations choice that differs from the dry run's is refused.
import { useEffect, useRef, useState } from 'react'
import { App, askAI, errorText, EventsOn, failure, Issue, output, Result } from '../../api'
import { ui } from '../../wailsjs/go/models'
import { IssueTable, ResultFrom, ResultMeta, resultMeta, staleReason } from '../../components'
import { Summary, SummaryPanel, troubleshootPrompt } from '../../screens/Post'
import { Hint, Pill, StepHead } from '../parts'
import type { Migration } from './migration'

type Counts = Record<string, number>

// One record the dry run does not send, with the reason (orchestrator.SkippedItem, phase 20t).
interface Skipped {
  dstId?: string
  entity: string
  file: string
  reason: string
  srcId: string
}
const kindLabel: Record<string, string> = {
  profile: 'Profile',
  reservation: 'Reservation',
  block: 'Block',
  rate: 'Rate',
  package: 'Package',
  stay: 'Stay',
  restriction: 'Restriction',
  file: 'File',
}
const fileName = (p: string) => p.split(/[\\/]/).pop() ?? p

export default function Review(props: { m: Migration; active: boolean; onBack: () => void; onNext: () => void }) {
  const { folder, choice, setChoice, gate, refreshGate, dryCancel, setDryCancel } = props.m
  const [dry, setDry] = useState<Result>()
  const [meta, setMeta] = useState<ResultMeta>()
  const [stale, setStale] = useState('')
  const [problems, setProblems] = useState<{ run: string; list: Issue[] }>()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [lines, setLines] = useState<string[]>([])
  const logEnd = useRef<HTMLDivElement>(null)

  // Log lines come from every command of the app; this step keeps only those of its dry run.
  const listening = useRef(false)
  useEffect(() => EventsOn('log', (l: string) => listening.current && setLines((ls) => [...ls, l])), [])
  // A block body: scrollIntoView may return a Promise, which React would call as a cleanup.
  useEffect(() => {
    logEnd.current?.scrollIntoView({ block: 'nearest' })
  }, [lines])
  // A new round (a post ended, another folder or hotel, phase 20u): the dry run of before goes.
  useEffect(() => {
    setDry(undefined)
    setMeta(undefined)
    setStale('')
    setProblems(undefined)
    setErr('')
    setLines([])
  }, [props.m.round])
  // UpdateYN is shared with Check: read it each time the step is shown.
  useEffect(() => {
    if (!props.active) return
    App.UpdateChanged()
      .then((v) => setChoice((c) => ({ ...c, updateChangedRecords: v }) as ui.PostChoice))
      .catch(() => {})
    refreshGate()
    if (meta) {
      const g = meta.clean ? App.PostGate(folder).then((x) => x.dryRun) : Promise.resolve(undefined)
      g.then((ok) => staleReason(meta, folder, ok)).then(setStale)
    }
  }, [props.active, folder, meta])

  const dryRun = async () => {
    setBusy(true)
    setErr('')
    setLines([])
    listening.current = true
    try {
      const r = await App.DryRun(folder, choice)
      listening.current = false
      setDry(r)
      setDryCancel(choice.cancellationSync)
      const s = output<Summary>(r)
      await loadProblems(s?.out)
      setMeta(await resultMeta(folder, r.exitCode !== 2 && (s?.problems?.errors ?? 1) === 0))
      setStale('')
    } catch (e) {
      setErr(errorText(e))
    }
    listening.current = false
    setBusy(false)
    await refreshGate()
    await props.m.refreshPost() // Step 5 takes its totals from this dry run
  }
  const loadProblems = async (runFolder?: string) => {
    if (!runFolder) {
      setProblems(undefined)
      return
    }
    try {
      setProblems({ run: runFolder.split(/[\\/]/).filter(Boolean).pop() ?? '', list: JSON.parse(await App.RunProblems(runFolder)) as Issue[] })
    } catch {
      setProblems(undefined)
    }
  }
  const opt = (k: keyof ui.PostChoice, on: boolean) => setChoice({ ...choice, [k]: on } as ui.PostChoice)
  const sum = output<Summary>(dry)
  const skipped = (sum?.skipped as Skipped[] | undefined) ?? []
  const cancelDiffers = dryCancel !== undefined && dryCancel !== choice.cancellationSync

  return (
    <>
      <StepHead
        title="Review the dry run"
        hint="See exactly what will be sent and what will be left out. The dry run plans every request without a cloud call: nothing reaches OPERA Cloud yet."
        back={{ label: 'Back: Map codes', title: 'Step 3: the codes still to map', onClick: props.onBack }}
        next={{ label: 'Next: Post', title: gate?.reason || 'Step 5: post to OPERA Cloud', onClick: props.onNext, disabled: !gate || !!gate.reason || cancelDiffers }}
      />
      <section className="n-card">
        <h2>Post options</h2>
        <div className="n-opts">
          <label className="n-check" title="Tick to check in the in-house guests, in their V5 room. Leave off to post them as reserved only.">
            <input type="checkbox" checked={choice.checkIn} onChange={(e) => opt('checkIn', e.target.checked)} />
            Room assignment + check-in
          </label>
          <label className="n-check" title="Tick to join V5 shared reservations into one room share. Leave off to post them as separate reservations.">
            <input type="checkbox" checked={choice.combineShares} onChange={(e) => opt('combineShares', e.target.checked)} />
            Combine shares
          </label>
          <label className="n-check" title="Reservations cancelled in V5 are cancelled in OPERA Cloud (created first when it lacks them). Run the dry run again after changing it.">
            <input type="checkbox" checked={choice.cancellationSync} onChange={(e) => opt('cancellationSync', e.target.checked)} />
            Cancel reservations
          </label>
          <label className="n-check" title="On: records already in OPERA Cloud are updated from V5 (overwrites changes made in OPERA Cloud). Off: they are skipped. Same setting in Check (UpdateYN).">
            <input
              type="checkbox"
              checked={choice.updateChangedRecords}
              onChange={(e) => {
                opt('updateChangedRecords', e.target.checked)
                App.SetUpdateChanged(e.target.checked).catch(() => {})
              }}
            />
            Update changed records
          </label>
        </div>
        <div className="n-row">
          <button type="button" className="n-btn primary" onClick={dryRun} disabled={busy || !folder} title="Plans every request of the folder with these options. No cloud call.">
            {busy ? 'Dry run…' : 'Run the dry run'}
          </button>
          {busy && (
            <button type="button" className="n-btn" onClick={() => App.Cancel()} title="Stops the dry run">
              Stop
            </button>
          )}
          <span className="n-dim">Post gate:</span>
          <Pill tone={gate?.validated ? 'ok' : 'bad'}>{gate?.validated ? 'Online check clean' : 'Online check needed'}</Pill>
          <Pill tone={gate?.dryRun ? 'ok' : 'bad'}>{gate?.dryRun ? 'Dry run clean' : 'Dry run needed'}</Pill>
        </div>
        {gate?.reason && <span className="n-dim">{gate.reason}</span>}
        <div className="n-old" style={{ width: '100%' }}>
          {cancelDiffers && <div className="msg warn">The dry run was made with Cancel reservations {dryCancel ? 'on' : 'off'}: run the dry run again.</div>}
          {gate?.forced && <div className="msg warn">Post all files is on: Failed and Ignore files are still in the folder. Records with errors are not sent.</div>}
          {err && <div className="msg err">{err}</div>}
          {failure(dry) && <div className="msg err">The dry run could not run: {failure(dry)}</div>}
          {!folder && <div className="msg warn">Choose the export folder in Check first.</div>}
          <ResultFrom label="Dry run" meta={meta} stale={stale} />
        </div>
      </section>

      {(busy || lines.length > 0) && (
        <section className="n-card n-old">
          <h2>Log</h2>
          <pre className="log" style={{ width: '100%' }}>
            {lines.join('\n')}
            <div ref={logEnd} />
          </pre>
        </section>
      )}

      {sum && (
        <>
          <div className="n-tiles" aria-label="What will be sent">
            {tiles(sum).map((t) => (
              <div key={t.name} className={'n-tile ' + (t.bad ? 'bad' : 'ok')} title={t.title}>
                <span className="n-tile-n">{t.n}</span>
                <span>{t.name}</span>
                {t.bad > 0 && <span className="n-dim">{t.bad} not sent</span>}
              </div>
            ))}
          </div>
          {skipped.length > 0 && (
            // Keyed by the run: a new dry run opens or closes the list again by its length.
            <details key={sum.run} className="n-card" open={skipped.length <= 20}>
              <summary style={{ cursor: 'pointer' }}>
                <h2 style={{ display: 'inline' }}>Not sent: already done or left out ({skipped.length})</h2>
                <Hint text="Records of the folder this dry run does not send, and why: already in OPERA Cloud (with its OPERA Cloud ID and the day it was posted), set aside to UPDATE, cancelled before the business date, or a stay that is over. A warning in Not sent, and why does not stop a record." />
              </summary>
              <div className="n-tablebox" style={{ maxHeight: 360, marginTop: 8 }}>
                <table className="n-table">
                  <thead>
                    <tr>
                      <th>Kind</th>
                      <th>V5 ID</th>
                      <th>OPERA Cloud ID</th>
                      <th>Reason</th>
                      <th>File</th>
                    </tr>
                  </thead>
                  <tbody>
                    {skipped.map((s, i) => (
                      <tr key={s.entity + s.srcId + s.file + i}>
                        <td>{kindLabel[s.entity] ?? s.entity}</td>
                        <td className="mono">{s.srcId || '—'}</td>
                        <td className="mono">{s.dstId || '—'}</td>
                        <td>{s.reason}</td>
                        <td className="mono" title={s.file}>
                          {fileName(s.file)}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </details>
          )}
          <div className="n-old">
            <SummaryPanel title={'Dry run (' + (dry?.exitCode === 0 ? 'clean' : 'see problems') + ')'} s={sum} />
          </div>
        </>
      )}
      {problems && problems.list.length > 0 && (
        <section className="n-card n-old">
          <div className="n-row" style={{ width: '100%' }}>
            <h2>Not sent, and why</h2>
            <span style={{ flex: 1 }} />
            {problems.run && (
              <button type="button" className="n-btn" onClick={() => askAI(troubleshootPrompt(problems.run, folder))} title="Ask the AI assistant to find the causes and write a troubleshooting report">
                ✦ Troubleshoot run
              </button>
            )}
          </div>
          <div style={{ width: '100%' }}>
            <IssueTable issues={problems.list} />
          </div>
        </section>
      )}
    </>
  )
}

// tiles turns each count section of the summary into one tile: what is planned (or created),
// and how many are not sent (failed, invalid, waiting, unfinished).
function tiles(s: Summary): { name: string; n: number; bad: number; title: string }[] {
  return Object.entries(s)
    .filter(([, v]) => v && typeof v === 'object' && !Array.isArray(v))
    .map(([name, v]) => {
      const c = v as Counts
      // Skipped records are not "not sent" by a problem: they are listed with their reason below.
      const bad = ['failed', 'invalid', 'waiting', 'unfinished'].reduce((t, k) => t + (typeof c[k] === 'number' ? c[k] : 0), 0)
      const title = Object.entries(c)
        .filter(([, n]) => typeof n === 'number')
        .map(([k, n]) => `${k} ${n}`)
        .join(', ')
      return { name, n: c.planned ?? c.created ?? 0, bad, title }
    })
    .filter((t) => t.name !== 'problems')
}
