import { useEffect, useRef, useState } from 'react'
import { AI_DONE, App, errorText, EventsOn } from '../api'
import { tools, ui } from '../wailsjs/go/models'
import { Quit } from '../wailsjs/runtime/runtime'
import { Info } from '../components'

const acceptHelp = 'Accept: the app copies the file to its Backup folder, then changes only this value.'

interface AIEvent {
  input?: string
  kind: 'text' | 'tool_call' | 'tool_result' | 'error' | 'done'
  text?: string
  tool?: string
}
// One entry of the chat: the user's question, or the assistant's answer with its tool steps.
interface Entry {
  role: 'user' | 'assistant'
  text: string
  steps: AIEvent[]
  error?: string
}

const providers: { id: string; label: string }[] = [
  { id: 'claude-api', label: 'Claude API (key in .env)' },
  { id: 'claude-code', label: 'Claude Code on this PC' },
  { id: 'codex', label: 'Codex on this PC' },
]

// The AI assistant (phase 10a), in the side panel of every screen or in its own window: choose
// the connection, then ask. The assistant reads the mapping files, cloud lists, exports, problems
// and reports through oxi2ohip's own tools; what it sees is masked (no card numbers, no personal
// data). It changes nothing in 10a.
// The conversation moves between the panel and the assistant's own window (⤢ and ⤓): one of
// them holds it, the other says it is away (internal/ui/aihandoff.go).
export default function Assistant(props: { onClose?: () => void; onPopOut?: () => void; ownWindow?: boolean }) {
  const [status, setStatus] = useState<ui.AIStatus>()
  const [provider, setProvider] = useState('claude-api')
  const [model, setModel] = useState('')
  const [key, setKey] = useState('')
  const [chat, setChat] = useState<Entry[]>([])
  const [question, setQuestion] = useState('')
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState<{ kind: string; text: string }>()
  const [files, setFiles] = useState<string[]>([])
  const [code, setCode] = useState('')
  // XML access (read_xml, propose_xml_change): the right code turns it on, a wrong or empty one
  // takes it away; a new conversation starts because the assistant's tools change.
  const unlockXML = async () => {
    try {
      await App.AIUnlockXML(code)
    } catch {
      // no message: the field says nothing about what it unlocks
    }
    setStatus(await App.AIStatus())
    setChat([])
    setCode('')
  }
  // Full XML access (phase 37g): shown only once XML access is on. The assistant then sees and may
  // change personal fields, which go to the AI provider; card data never. A new conversation starts.
  const setFullAccess = async (on: boolean) => {
    try {
      setStatus(await App.AISetXMLFullAccess(on))
      setChat([])
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
  }
  const [changes, setChanges] = useState<tools.XMLChange[]>([])
  const loadChanges = () =>
    App.AIXMLChanges()
      .then(setChanges)
      .catch(() => undefined)
  useEffect(() => {
    loadChanges()
  }, [])
  // accept applies one proposed export-file change: the app backs the file up and changes only
  // that value (phase 10c).
  const accept = async (c: tools.XMLChange) => {
    try {
      const backup = await App.AIApplyXMLChange(c.id)
      setMsg({ kind: 'ok', text: `Changed ${baseName(c.file)}: ${c.items?.length ? `${c.items.length} fields` : `${c.path} ${c.from} → ${c.to}`}. Backup: ${backup}. Check the files again (Step 2).` })
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
    loadChanges()
  }
  const reject = async (c: tools.XMLChange) => {
    await App.AIRejectXMLChange(c.id).catch((e) => setMsg({ kind: 'err', text: errorText(e) }))
    loadChanges()
  }
  const bottom = useRef<HTMLDivElement>(null)

  // load shows the conversation this window holds, with its chat from the transcript (also after
  // it came over from the other window).
  const load = async () => {
    const s = await App.AIStatus()
    setStatus(s)
    setProvider(s.provider)
    setModel(s.model)
    setChat((await App.AIChat()) as unknown as Entry[])
    setFiles(await App.AIFiles())
    loadChanges()
    return s
  }
  // A question asked while the conversation was away waits until it is back.
  const pending = useRef('')
  const loaded = async () => {
    const s = await load()
    const q = pending.current
    if (q && !s.away) {
      pending.current = ''
      askRef.current(q)
    }
  }
  useEffect(() => {
    load().catch((e) => setMsg({ kind: 'err', text: errorText(e) }))
  }, [])
  useEffect(() => EventsOn('ai-handoff', () => loaded().catch((e) => setMsg({ kind: 'err', text: errorText(e) }))), [])
  useEffect(() => EventsOn('ai-message', (text: string) => setMsg({ kind: 'err', text })), [])

  const popOut = async () => {
    try {
      await App.AIPopOut()
      await load()
      props.onPopOut?.()
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
  }
  const dock = async () => {
    try {
      await App.AIDock(false)
      Quit()
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
  }
  const bringBack = async () => {
    setMsg(undefined)
    try {
      const r = await App.AIReclaim()
      if (r === 'asked') setMsg({ kind: 'warn', text: 'Asked the assistant window to come back. If it is still answering, wait or press Stop there, then ⤓.' })
      else await loaded()
      if (r === 'new') setMsg({ kind: 'warn', text: 'The assistant window had closed without handing its conversation back: a new conversation starts here.' })
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
  }
  // Steps of the answer being written arrive as "ai" events.
  useEffect(
    () =>
      EventsOn('ai', (e: AIEvent) =>
        setChat((c) => {
          const last = c[c.length - 1]
          if (!last || last.role !== 'assistant') return c
          const next = { ...last, steps: [...last.steps] }
          if (e.kind === 'text') next.text += e.text ?? ''
          else if (e.kind === 'error') next.error = e.text
          else if (e.kind === 'tool_call' || e.kind === 'tool_result') next.steps.push(e)
          return [...c.slice(0, -1), next]
        }),
      ),
    [],
  )
  useEffect(() => {
    bottom.current?.scrollIntoView({ block: 'end' })
  }, [chat])

  const saveConnection = async () => {
    try {
      if (key.trim()) {
        await App.SaveEnv({ AI_API_KEY: key.trim() })
        setKey('')
      }
      const s = await App.SetAI({ provider, model } as ui.AISettings)
      setStatus(s)
      setChat([])
      setMsg({ kind: 'ok', text: 'Connection saved. A new conversation starts with the next question.' })
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
  }
  const ask = async (text: string) => {
    if (!text.trim() || busy) return
    if (status?.away) {
      // A screen asked (✦ Explain, Suggest with AI): the conversation comes back to the panel.
      pending.current = text
      bringBack()
      return
    }
    setMsg(undefined)
    setQuestion('')
    setChat((c) => [...c, { role: 'user', text, steps: [] }, { role: 'assistant', text: '', steps: [] }])
    setBusy(true)
    try {
      await App.AIAsk(text)
    } catch (e) {
      setChat((c) => [...c.slice(0, -1), { ...c[c.length - 1], error: errorText(e) }])
    }
    setBusy(false)
    App.AIStatus().then(setStatus)
    App.AIFiles().then(setFiles)
    loadChanges()
    window.dispatchEvent(new Event(AI_DONE))
  }
  // A question handed over by another screen (askAI) is asked here; the ref keeps it current.
  const askRef = useRef(ask)
  askRef.current = ask
  useEffect(() => {
    const onAsk = (e: Event) => askRef.current((e as CustomEvent<string>).detail)
    window.addEventListener('ai-ask', onAsk)
    return () => window.removeEventListener('ai-ask', onAsk)
  }, [])
  const newChat = () => {
    App.AINew()
    setChat([])
    setFiles([])
  }

  const cli = status?.clis.find((c) => c.kind === provider)
  const ready = provider === 'claude-api' ? status?.keySet || !!key.trim() : !!cli
  const connected = status ? (status.provider === 'claude-api' ? status.keySet : !!status.clis.find((c) => c.kind === status.provider)) : false
  const label = providers.find((p) => p.id === (status?.provider ?? provider))?.label

  const head = (
    <div className="row ai-head">
      <h2 style={{ margin: 0 }}>✦ AI assistant</h2>
      <span className="grow" />
      {!props.ownWindow && !status?.away && (
        <button className="b" onClick={popOut} disabled={busy} title="move this conversation to a window of its own">
          ⤢
        </button>
      )}
      {props.ownWindow && !status?.away && (
        <button className="b" onClick={dock} disabled={busy} title="move this conversation back to the main window's panel">
          ⤓
        </button>
      )}
      {props.onClose && (
        <button className="b" onClick={props.onClose} title="close the panel (the conversation stays)">
          ×
        </button>
      )}
    </div>
  )
  if (status?.away)
    return (
      <>
        {head}
        {msg && <div className={'msg ' + msg.kind}>{msg.text}</div>}
        <div className="panel">
          <p style={{ marginTop: 0 }}>{props.ownWindow ? 'The conversation is back in the main window.' : 'The assistant is open in its own window, with this conversation.'}</p>
          {!props.ownWindow && (
            <button className="b primary" onClick={bringBack}>
              ⤓ Bring it back here
            </button>
          )}
        </div>
      </>
    )

  return (
    <>
      {head}
      <p className="sub">
        Reads your mapping, exports, problems and runs with V5OC's own tools, masked (no card numbers, no names or contacts), explains them, and saves files you ask for (reports, CSVs) in this
        conversation's folder. It can also read OPERA Cloud for the selected hotel (never a change). It changes nothing else.
      </p>
      {status?.cloudReads === 'production' && (
        <p>
          <span className="badge warn" title="The assistant reads this production hotel in OPERA Cloud (GET calls only, masked); it can never post or change anything.">
            Production: read only
          </span>
        </p>
      )}
      {status?.cloudReads === 'production-off' && (
        <p>
          <span className="badge" title="Claude Code and Codex on this PC never read a production hotel; connect through the Claude API to let the assistant read OPERA Cloud here.">
            Production: no OPERA Cloud reads through this connection
          </span>
        </p>
      )}
      {msg && <div className={'msg ' + msg.kind}>{msg.text}</div>}

      <details className="panel" open={!connected}>
        <summary>
          <b>Connection</b> {connected ? <span className="badge ok">{label}</span> : <span className="badge warn">not set up</span>}
        </summary>
        <div style={{ height: 10 }} />
        <div className="grid2">
          <span>Connect through</span>
          <select value={provider} onChange={(e) => setProvider(e.target.value)}>
            {providers.map((p) => (
              <option key={p.id} value={p.id}>
                {p.label}
              </option>
            ))}
          </select>
          {provider === 'claude-api' ? (
            <>
              <span>Claude API key</span>
              <input
                type="password"
                value={key}
                onChange={(e) => setKey(e.target.value)}
                aria-label="Claude API key"
                title={status?.keySet ? 'Set: type a new key to replace it; it is never shown' : 'The Claude API key; saved in .env, never shown'}
              />
            </>
          ) : (
            <>
              <span>Found on this PC</span>
              <span className={cli ? 'mono' : 'badge err'}>
                {cli ? `${cli.path} ${cli.version}` : `not found: install ${provider === 'codex' ? 'Codex' : 'Claude Code'} and sign in, then restart V5OC`}
              </span>
            </>
          )}
          {/* XML access: no label or text, by request; an empty field and a blank button, the same
              whether access is on or off. The right code turns it on, anything else turns it off. */}
          <span />
          <span className="row">
            <input type="password" value={code} onChange={(e) => setCode(e.target.value)} style={{ width: 140 }} onKeyDown={(e) => e.key === 'Enter' && unlockXML()} />
            <button className="b small blank" onClick={unlockXML} disabled={busy} aria-label=" " />
          </span>
          {status?.xmlAccess && (
            <>
              <span>Full XML access</span>
              <span className="row">
                <span className={status.xmlFullAccess ? 'badge warn' : 'sub'}>
                  {status.xmlFullAccess
                    ? 'On: names, e-mails and addresses of the export are sent to the AI provider; cards never'
                    : 'Off: personal data is masked and cannot be changed'}
                </span>
                <button className="b small" onClick={() => setFullAccess(!status.xmlFullAccess)} disabled={busy}>
                  {status.xmlFullAccess ? 'Turn off' : 'Turn on'}
                </button>
              </span>
            </>
          )}
          <span>Model</span>
          <input
            className="mono"
            value={model}
            onChange={(e) => setModel(e.target.value)}
            title={provider === 'claude-api' ? `Empty: ${status?.defaultModel ?? ''} (the default); or another model, e.g. claude-sonnet-5-5` : 'Empty: the CLI default'}
          />
        </div>
        <div className="row" style={{ marginTop: 10 }}>
          <button className="b primary" onClick={saveConnection} disabled={busy}>
            Save connection
          </button>
          <button
            className="b"
            onClick={() => ask('Test: list my mapping files with list_mapping_files and tell me how many there are, in one sentence.')}
            disabled={busy || !ready}
            title={provider === 'codex' ? 'Codex support is not tried yet on a PC with Codex.' : undefined}
          >
            Test
          </button>
        </div>
      </details>

      <div className="panel">
        <div className="row" style={{ marginBottom: 8 }}>
          <h3 style={{ margin: 0 }}>Chat</h3>
          {status?.session && <span className="sub mono">runs/ai/{status.session}</span>}
          <span className="grow" />
          <button className="b" onClick={newChat} disabled={busy || chat.length === 0}>
            New conversation
          </button>
        </div>
        <div className="chat">
          {chat.map((e, i) => (
            <div key={i} className={'chatmsg ' + e.role}>
              {e.steps.map((s, k) =>
                s.kind === 'tool_call' ? (
                  <div key={k} className="step mono">
                    ▸ {s.tool} {s.input && s.input !== '{}' ? s.input : ''}
                  </div>
                ) : (
                  <div key={k} className="step result mono">
                    {s.text}
                  </div>
                ),
              )}
              {e.text && <div className="chattext">{e.text}</div>}
              {e.role === 'assistant' && !e.text && !e.error && busy && i === chat.length - 1 && <div className="sub">working…</div>}
              {e.error && <div className="msg err">{e.error}</div>}
            </div>
          ))}
          <div ref={bottom} />
        </div>
        {changes.length > 0 && (
          <div className="ai-changes">
            <div className="row">
              <b>
                ✦ File changes to review ({changes.length})
                <Info text={acceptHelp} />
              </b>
            </div>
            {changes.map((c) => (
              <div key={c.id} className="ai-change">
                <div className="mono">
                  {baseName(c.file)}{c.path ? ` · ${c.path}` : ''}
                  {c.full && <span className="badge warn"> full access</span>}
                </div>
                {c.items?.length ? (
                  <div>
                    <b>{c.items.length} fields</b> <span className="sub">{c.reason}</span>
                    {c.items.slice(0, 20).map((it) => (
                      <div key={`${it.op}${it.path}${it.from}`} className="mono">
                        {it.op === 'remove' ? (
                          <>remove {it.path}</>
                        ) : it.op === 'replace' ? (
                          <>
                            replace {it.path === '/' ? 'the whole file' : it.path} ({(it.xml ?? '').length} characters):{' '}
                            <span className="new">{(it.xml ?? '').slice(0, 400)}{(it.xml ?? '').length > 400 ? ' …' : ''}</span>
                          </>
                        ) : it.op === 'add' ? (
                          <>
                            add to {it.path}: <span className="new">{it.xml}</span>
                          </>
                        ) : (
                          <>
                            {it.op === 'replace_all' ? 'all ' : ''}
                            {it.path}: <span className="old">{it.from}</span> → <span className="new">{it.to}</span>
                          </>
                        )}
                      </div>
                    ))}
                    {c.items.length > 20 && <div className="sub">… and {c.items.length - 20} more</div>}
                  </div>
                ) : (
                  <div>
                    <span className="mono old">{c.from}</span> → <span className="mono new">{c.to}</span> <span className="sub">{c.reason}</span>
                  </div>
                )}
                <div className="row">
                  <span className="sub mono grow" title={c.file}>
                    {c.file}
                  </span>
                  <button className="b primary small" onClick={() => accept(c)} title={acceptHelp}>
                    Accept
                  </button>
                  <button className="b small" onClick={() => reject(c)}>
                    Reject
                  </button>
                </div>
              </div>
            ))}
          </div>
        )}
        {files.length > 0 && (
          <div className="ai-files">
            <b>Saved files</b> <span className="sub mono">runs/ai/{status?.session}</span>
            {files.map((f) => (
              <div key={f} className="row">
                <span className="mono grow">📄 {f}</span>
                <button className="b" onClick={() => App.AIOpenFile(f).catch((e) => setMsg({ kind: 'err', text: errorText(e) }))} title="show the file in Explorer">
                  Open
                </button>
              </div>
            ))}
          </div>
        )}
        <div className="row" style={{ marginTop: 10, alignItems: 'flex-end' }}>
          <span className="field-label">Question</span>
          <textarea
            className="grow"
            rows={2}
            value={question}
            aria-label="Question"
            title={ready ? 'Ask the assistant, e.g. "Explain the problems of the last dry run." Enter sends, Shift+Enter starts a new line.' : 'Set up the connection first'}
            disabled={!ready}
            onChange={(e) => setQuestion(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.shiftKey) {
                e.preventDefault()
                ask(question)
              }
            }}
          />
          {busy ? (
            <button className="b danger" onClick={() => App.AIStop()}>
              Stop
            </button>
          ) : (
            <button className="b primary" onClick={() => ask(question)} disabled={!ready || !question.trim()}>
              Ask
            </button>
          )}
        </div>
      </div>
    </>
  )
}

// baseName is the file name of a path.
function baseName(p: string): string {
  return p.split(/[\\/]/).pop() ?? p
}
