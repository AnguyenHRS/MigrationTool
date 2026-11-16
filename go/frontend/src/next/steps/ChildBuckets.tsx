// Child ages on the Connection screen (phase 26a; docs/child-ages.md "Connection screen"): the
// child buckets in use, each highlighted with the ages it includes. No button (user,
// 2026-11-16): the settings check Step 1 runs once connected reads OPERA Cloud's buckets
// (getOperaSettings, read-only) and saves them by themselves when they changed or were never
// loaded; this section shows the result.
import { useEffect, useState } from 'react'
import { App, errorText, Result } from '../../api'
import type { ui } from '../../wailsjs/go/models'
import { Pill, Tone } from '../parts'
import { postingFields, PostingField } from '../../screens/Postings'

const defaultBuckets = [
  [0, 9],
  [10, 12],
  [13, 15],
]

const same = (a: number[][] | undefined, b: number[][] | undefined) => JSON.stringify(a ?? []) === JSON.stringify(b ?? [])

function when(at: string): string {
  const d = new Date(at)
  return isNaN(d.getTime()) ? at : d.toLocaleString(undefined, { day: '2-digit', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' })
}

// BucketBoxes shows each bucket highlighted on its own: its number, its range and the ages it
// includes (both ends), so the hotel sees at a glance which age lands where.
function BucketBoxes(props: { buckets: number[][] }) {
  const box = {
    border: '1px solid var(--n-accent)',
    background: 'var(--n-accent-tint)',
    borderRadius: 'var(--n-r-s)',
    padding: '6px 12px',
    minWidth: 110,
  }
  if (props.buckets.length === 0) return <div style={box}>Off: no child buckets in OPERA Cloud</div>
  return (
    <div className="n-row" style={{ flexWrap: 'wrap', gap: 8 }}>
      {props.buckets.map((r, i) => (
        <div key={i} style={box}>
          <div className="n-dim" style={{ fontSize: 12 }}>Bucket {i + 1}</div>
          <div className="mono" style={{ fontSize: 18, fontWeight: 600, color: 'var(--n-accent)' }}>
            {r[0]}–{r[1]}
          </div>
          <div className="n-dim" style={{ fontSize: 12 }}>{r[0] === r[1] ? `age ${r[0]} only` : `ages ${r[0]} to ${r[1]} included`}</div>
        </div>
      ))}
    </div>
  )
}

// bucketField is the childBuckets row of the last settings check.
export function bucketField(r: Result | undefined): PostingField | undefined {
  return postingFields(r).find((f) => f.key === 'childBuckets')
}

const pill: Partial<Record<PostingField['status'], [Tone, string]>> = {
  ok: ['ok', 'Same as OPERA Cloud'],
  differs: ['bad', 'Differs from OPERA Cloud'],
  notLoaded: ['warn', 'Not loaded'],
  unread: ['warn', 'Not checked'],
}

export default function ChildBuckets(props: { check?: Result; checking?: boolean }) {
  const [cur, setCur] = useState<ui.ChildBuckets>()
  const [err, setErr] = useState('')
  // Read again after each check: the check may just have saved OPERA Cloud's buckets.
  useEffect(() => {
    App.ChildBucketSettings()
      .then((c) => {
        setCur(c)
        setErr('')
      })
      .catch((e) => setErr(errorText(e)))
  }, [props.check])

  const source = !cur
    ? ''
    : cur.loaded
      ? `loaded from OPERA Cloud on ${when(cur.loaded)}`
      : same(cur.buckets, defaultBuckets)
        ? 'not loaded: default buckets'
        : 'not loaded: buckets typed in the settings file'
  const f = bucketField(props.check)
  const p = f && pill[f.status]

  return (
    <section className="n-card n-form">
      <div className="n-row">
        <strong>Child buckets in use</strong>
        {source && <span className="n-dim">({source})</span>}
      </div>
      {cur && <BucketBoxes buckets={cur.buckets ?? []} />}
      {props.checking && <div className="n-dim">Reading the child buckets from OPERA Cloud…</div>}
      {!props.checking && f && p && (
        <div className="n-row" title={f.fix}>
          <Pill tone={p[0]}>{p[1]}</Pill>
          <span className="n-dim">{f.message}</span>
        </div>
      )}
      {!props.checking && !f && <div className="n-dim">Read from OPERA Cloud once the connection test passes.</div>}
      {err && <div className="n-msg err">{err}</div>}
    </section>
  )
}
