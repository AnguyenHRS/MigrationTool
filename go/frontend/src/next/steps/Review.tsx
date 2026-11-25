// Step 4 Review (phase 20c; one card by situation since 20n): the post options, then the dry
// run made with them (App.DryRun), its one outcome line, the problems grouped with the fix
// first, and everything else under a closed Details. The dry run runs by itself once per folder
// and round when the step opens after a clean Check and no dry run holds; a changed option that
// changes the plan (Cancel reservations, Combine shares, 20x) asks for it again with one button.
// A clean dry run opens the second half of the Post gate; Step 5 posts with the same options.
import { useEffect, useRef, useState } from 'react'
import { App, askAI, errorText, EventsOn, failure, Issue, output, Result } from '../../api'
import { IssueTable, ResultFrom, ResultMeta, resultMeta, staleReason } from '../../components'
import { Summary, SummaryPanel, troubleshootPrompt } from '../../screens/Post'
import { Attention, AttentionItem, Disclose, Hint, Pill, StepHead } from '../parts'
import { explainGroup, groupErrors, plural } from './checkModel'
import type { Migration } from './migration'
import { operationsOf, OptionsWarning, PostOptions } from './PostOptions'
import { kindCounts, planOutcome, Skipped } from './reviewModel'

const kindLabel: Record<string, string> = {
  profile: 'Profile',
  reservation: 'Reservation',
  block: 'Block',
  rate: 'Rate',
  package: 'Package',
  packageGroup: 'Package group',
  stay: 'Stay',
  restriction: 'Restriction',
  file: 'File',
}
const fileName = (p: string) => p.split(/[\\/]/).pop() ?? p
const runName = (out: string) => out.split(/[\\/]/).filter(Boolean).pop() ?? ''

export default function Review(props: { m: Migration; active: boolean; onBack: () => void; onNext: () => void; onCheck: () => void }) {
  const m = props.m
  const { folder, gate, refreshGate, setDryCancel, planChange } = m
  const [dry, setDry] = useState<Result>()
  const [meta, setMeta] = useState<ResultMeta>()
  const [stale, setStale] = useState('')
  const [problems, setProblems] = useState<{ out: string; list: Issue[] }>()
  const [busy, setBusy] = useState(false)
  const [stopped, setStopped] = useState(false)
  const [err, setErr] = useState('')
  const [lines, setLines] = useState<string[]>([])
  const [details, setDetails] = useState(false)
  // autoFor is the folder and round of the last dry run started by itself (kept before it
  // starts, so a failure is not tried again by itself).
  const [autoFor, setAutoFor] = useState('')
  const running = useRef(false)
  const stopRef = useRef(false)
  const logEnd = useRef<HTMLDivElement>(null)

  // Log lines come from every command of the app; this step keeps only those of its dry run.
  const listening = useRef(false)
  useEffect(() => EventsOn('log', (l: string) => listening.current && setLines((ls) => [...ls.slice(-500), l])), [])
  // A block body: scrollIntoView may return a Promise, which React would call as a cleanup.
  useEffect(() => {
    if (details) logEnd.current?.scrollIntoView({ block: 'nearest' })
  }, [lines, details])
  // A new round (a post ended, another folder or hotel, phase 20u): the dry run of before goes.
  useEffect(() => {
    setDry(undefined)
    setMeta(undefined)
    setStale('')
    setProblems(undefined)
    setErr('')
    setStopped(false)
    setLines([])
  }, [m.round])
  // The options are read each time the step is shown.
  useEffect(() => {
    if (!props.active) return
    m.refreshOptions()
    refreshGate()
    m.refreshPost()
  }, [props.active, folder])
  // Back on the step: is this session's dry run still about this folder?
  useEffect(() => {
    if (!props.active || !meta) return
    const g = meta.clean ? App.PostGate(folder).then((x) => x.dryRun) : Promise.resolve(undefined)
    g.then((ok) => staleReason(meta, folder, ok)).then(setStale)
  }, [props.active, folder, meta])

  const dryRun = async () => {
    if (running.current || !folder) return
    running.current = true
    stopRef.current = false
    setBusy(true)
    setStopped(false)
    setErr('')
    setLines([])
    setStale('')
    listening.current = true
    const choice = m.choice
    try {
      const r = await App.DryRun(folder, choice)
      if (stopRef.current) {
        setStopped(true)
        setDry(undefined)
        setMeta(undefined)
      } else {
        setDry(r)
        setDryCancel(choice.cancellationSync)
        const s = output<Summary>(r)
        setMeta(await resultMeta(folder, r.exitCode !== 2 && (s?.problems?.errors ?? 1) === 0))
      }
    } catch (e) {
      if (stopRef.current) setStopped(true)
      else setErr(errorText(e))
    }
    listening.current = false
    running.current = false
    setBusy(false)
    await refreshGate()
    await m.refreshPost() // Step 5 takes its totals from this dry run
  }
  const stop = () => {
    stopRef.current = true
    App.Cancel()
  }

  // By itself: the step is open, the online check holds, no dry run holds, the options fit and
  // none of ours ran for this folder and round. A dry run that holds (e.g. after a restart) is
  // shown, not run again.
  const autoKey = folder + '|' + m.round
  // Go runs one command at a time: the step tells the shell while its dry run runs (20y), and
  // its own dry run never starts while another task runs.
  useEffect(() => m.setRunning('the dry run', busy), [busy])
  useEffect(() => {
    if (!props.active || !folder || !gate || busy || running.current || m.running) return
    if (!gate.validated || gate.dryRun || gate.files === 0 || planChange || autoFor === autoKey) return
    setAutoFor(autoKey)
    dryRun()
  }, [props.active, folder, gate, busy, planChange, autoKey, autoFor, m.running])

  // The dry run shown: the one just made, else the folder's saved one while it holds.
  const saved = !dry && gate?.dryRun ? (m.post?.dryRun as Summary | undefined) : undefined
  const sum = output<Summary>(dry) ?? saved
  const skipped = (sum?.skipped as Skipped[] | undefined) ?? []
  const ops = operationsOf(sum)
  // The problems of the dry run shown, read once per run folder.
  const out = sum?.out ?? ''
  useEffect(() => {
    if (!out || problems?.out === out) return
    App.RunProblems(out)
      .then((raw) => setProblems({ out, list: JSON.parse(raw) as Issue[] }))
      .catch(() => setProblems({ out, list: [] }))
  }, [out])
  const issues = problems?.out === out ? problems.list : []

  const failed = err || failure(dry)
  const situation = !folder
    ? 'nofolder'
    : busy
      ? 'planning'
      : stopped
        ? 'stopped'
        : failed
          ? 'failed'
          : !gate
            ? 'loading'
            : gate.files === 0
              ? 'empty'
              : !gate.validated
                ? 'notchecked'
                : planChange
                  ? 'changed'
                  : sum
                    ? 'planned'
                    : 'waiting'
  const outcome = sum ? planOutcome(sum) : undefined
  const clean = !!gate?.dryRun && !stale

  const runBtn = (primary: boolean, label = 'Run the dry run again') => (
    <button type="button" className={'n-btn' + (primary ? ' primary' : '')} onClick={dryRun} disabled={busy || !folder} title="Plans every request of the folder with these options. No cloud call: nothing reaches OPERA Cloud.">
      {label}
    </button>
  )
  const checkBtn = (
    <button type="button" className="n-btn primary" onClick={props.onCheck} title="Step 2: check the files with the mapping and the OPERA Cloud lists">
      Go to Check
    </button>
  )

  // Needs attention: the errors of the dry run grouped, the fix first (as in Check, 20m).
  const items: AttentionItem[] = []
  if (situation === 'planned' || situation === 'changed') {
    for (const g of groupErrors(issues)) {
      const scope = `${plural(g.files, 'file')}${g.records ? ', ' + plural(g.records, 'record') : ''}`
      items.push({
        key: g.key,
        fix: (
          <div className="n-row">
            <span>
              {g.kind === 'map' ? (
                <>
                  Map codes: {g.codes.length ? plural(g.codes.length, 'code') + ' of ' : ''}
                  <span className="mono">{g.title}</span> {g.codes.length ? 'have no OPERA Cloud code' : ''} ({scope})
                </>
              ) : (
                `${g.fix} (${scope})`
              )}
            </span>
            {g.kind === 'map' ? (
              <button type="button" className="n-btn" onClick={props.onBack} title="Step 3: pick the OPERA Cloud code for each V5 code, then Check again">
                Map codes
              </button>
            ) : (
              <button type="button" className="n-btn" onClick={() => askAI(explainGroup(g))} title="Ask the AI assistant what this means and what to fix">
                ✦ Explain
              </button>
            )}
          </div>
        ),
        detail: g.kind === 'map' && g.codes.length ? <span className="mono">{g.codes.slice(0, 12).join(', ') + (g.codes.length > 12 ? ', …' : '')}</span> : `${g.first.entity ? g.first.entity + ': ' : ''}${g.first.problem}`,
      })
    }
  }

  return (
    <>
      <StepHead
        title="Review the dry run"
        hint="The dry run runs by itself after a clean Check: it plans every request with the options below and shows what will be sent and what will not. Nothing reaches OPERA Cloud yet."
        back={{ label: 'Back: Map codes', title: 'Step 3: the codes still to map', onClick: props.onBack, step: 2 }}
        next={{ label: 'Next: Post', title: planChange || gate?.reason || 'Step 5: post to OPERA Cloud', onClick: props.onNext, disabled: !gate || !!gate.reason || !!planChange, primary: clean, step: 4 }}
      />
      <section className="n-card n-form" style={{ maxWidth: 'none' }} aria-live="polite">
        <OptionsWarning options={m.options} busy={busy} reset={() => App.ResetPostOptions().then(() => m.refreshOptions()).catch((e) => setErr(String(e?.message ?? e)))} />
        <PostOptions m={m} ops={ops} />
        <label className="n-row" title="Packages this tool created are read back from OPERA Cloud and sent again with every V5 period (putPackage) when one is missing, for packages posted before 2026-11-24, when past periods were left out. Packages matched to the hotel's own are never sent. Not saved: tick it for each post that needs it.">
          <input type="checkbox" checked={!!m.choice.resendPackages} disabled={busy} onChange={(e) => m.setChoice({ ...m.choice, resendPackages: e.target.checked } as typeof m.choice)} />
          <span>Resend packages with all V5 periods</span>
        </label>
        {situation === 'nofolder' && (
          <div className="n-row">
            <Pill tone="idle">No folder</Pill>
            <span>Choose the export folder in Check first.</span>
            {checkBtn}
          </div>
        )}
        {situation === 'empty' && (
          <div className="n-row">
            <Pill tone="idle">No files</Pill>
            <span>The folder has no XML file. Put the next V5 export in it, then Check.</span>
            {checkBtn}
          </div>
        )}
        {situation === 'notchecked' && (
          <div className="n-row">
            <Pill tone="idle">Check first</Pill>
            <span>{gate?.reason || 'Run the check of this folder first.'}</span>
            {checkBtn}
          </div>
        )}
        {situation === 'waiting' && (
          <div className="n-row">
            <Pill tone="idle">No dry run</Pill>
            {runBtn(true, 'Run the dry run')}
          </div>
        )}
        {situation === 'planning' && (
          <div className="n-row">
            <Pill tone="idle">Planning…</Pill>
            <span className="n-dim mono">{lines[lines.length - 1] ?? 'Reading the files'}</span>
            <button type="button" className="n-btn" onClick={stop} title="Stops the dry run; nothing was sent">
              Stop
            </button>
          </div>
        )}
        {situation === 'stopped' && (
          <div className="n-row">
            <Pill tone="warn">Stopped</Pill>
            <span>The dry run was stopped.</span>
            {runBtn(true)}
          </div>
        )}
        {situation === 'failed' && (
          <>
            <div className="n-row">
              <Pill tone="bad">Could not run</Pill>
              <span>{failed}</span>
            </div>
            <div className="n-row">{runBtn(true)}</div>
          </>
        )}
        {situation === 'changed' && (
          <div className="n-row">
            <Pill tone="warn">Options changed</Pill>
            <span>{planChange}: the dry run must run again before the post.</span>
            {runBtn(true)}
          </div>
        )}
        {situation === 'planned' && outcome && (
          <>
            <div className="n-row">
              <Pill tone={clean ? (outcome.tone === 'bad' ? 'warn' : outcome.tone) : 'bad'}>{clean ? 'Ready' : 'Not ready'}</Pill>
              <span>{outcome.line}</span>
            </div>
            {saved && <div className="n-dim">From the dry run made earlier ({sum?.run}); the folder has not changed since.</div>}
            {gate?.forced && <div className="n-dim">Post all files is on: Failed and Ignore files are still in the folder. Records with errors are not sent.</div>}
            {!clean && !stale && outcome.errors > 0 && !gate?.forced && <div className="n-dim">The Post gate stays closed while the dry run has errors: fix what Needs attention lists, then Check again.</div>}
            {stale && <div className="n-msg err">{stale}</div>}
            <div className="n-row">
              {clean && (
                <button type="button" className="n-btn primary" onClick={props.onNext} title="Step 5: post to OPERA Cloud">
                  Next: Post
                </button>
              )}
              {runBtn(!clean)}
            </div>
          </>
        )}
      </section>

      <Attention items={items} />

      {(sum || lines.length > 0) && (
        <Disclose label="Details (counts per kind, every problem, the records not sent, the log)" title="Everything the dry run planned and found" open={details} onToggle={setDetails}>
          {sum && (
            <>
              <ResultFrom label="Dry run" meta={meta} stale={stale} />
              <table className="n-table" style={{ width: 'auto' }}>
                <thead>
                  <tr>
                    <th>Kind</th>
                    <th>To send</th>
                    <th>With errors</th>
                    <th>Waiting</th>
                  </tr>
                </thead>
                <tbody>
                  {kindCounts(sum).map((k) => (
                    <tr key={k.name} title={k.title}>
                      <td>{k.name}</td>
                      <td>{k.send}</td>
                      <td>{k.invalid}</td>
                      <td>{k.waiting}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
              <SummaryPanel title={'Dry run ' + (sum.run ?? '')} s={sum} />
            </>
          )}
          {issues.length > 0 && (
            <>
              <div className="n-row" style={{ width: '100%' }}>
                <h3 style={{ margin: 0 }}>Every problem ({issues.length})</h3>
                <span style={{ flex: 1 }} />
                <button type="button" className="n-btn" onClick={() => askAI(troubleshootPrompt(runName(out), folder))} title="Ask the AI assistant to find the causes and write a troubleshooting report">
                  ✦ Troubleshoot run
                </button>
              </div>
              <IssueTable issues={issues} />
            </>
          )}
          {skipped.length > 0 && (
            <>
              <h3 style={{ margin: 0 }}>
                Not sent: already done or left out ({skipped.length})
                <Hint text="Records of the folder this dry run does not send, and why: already in OPERA Cloud (with its OPERA Cloud ID and the day it was posted), set aside to UPDATE, cancelled before the business date, or a stay that is over." />
              </h3>
              <div className="n-tablebox" style={{ maxHeight: 360 }}>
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
            </>
          )}
          {lines.length > 0 && (
            <>
              <h3 style={{ margin: 0 }}>Log</h3>
              <pre className="log" style={{ width: '100%' }}>
                {lines.join('\n')}
                <div ref={logEnd} />
              </pre>
            </>
          )}
        </Disclose>
      )}
    </>
  )
}
