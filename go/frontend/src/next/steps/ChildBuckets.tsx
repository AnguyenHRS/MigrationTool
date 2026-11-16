// Child ages on the Connection screen (phase 26a; docs/child-ages.md "Connection screen"): the
// child buckets in use, each highlighted with the ages it includes. No button (user,
// 2026-11-16): the settings check Step 1 runs once connected reads OPERA Cloud's buckets
// (getOperaSettings, read-only) and saves them by themselves when they changed or were never
// loaded; this section shows the result. Phase 26b: the switch "Allow amending child ages from
// the extract" (amendChildAges, no day code) with the ages per V5 bucket (childBucketAges) and
// the age of a child in no V5 bucket (childAgeNoBucket) under it; greyed out while the buckets
// are not loaded from OPERA Cloud, since ages are never fitted to buckets OPERA Cloud did not give.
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

const V5_BUCKETS = 5

// ageOf turns an age input into a number, or undefined when empty; NaN when not 0-17.
function ageOf(v: string): number | undefined {
  const t = v.trim()
  if (t === '') return undefined
  const n = Number(t)
  return Number.isInteger(n) && n >= 0 && n <= 17 ? n : NaN
}

// AmendSwitch is the switch and its two fields.
function AmendSwitch(props: { cur: ui.ChildBuckets; onSaved: (c: ui.ChildBuckets) => void }) {
  const { cur } = props
  const [ages, setAges] = useState<string[]>([])
  const [noBucket, setNoBucket] = useState('')
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState<[string, string]>()
  useEffect(() => {
    const a = cur.bucketAges ?? []
    setAges(Array.from({ length: V5_BUCKETS }, (_, i) => (i < a.length ? String(a[i]) : '')))
    setNoBucket(cur.noBucket === undefined || cur.noBucket === null ? '' : String(cur.noBucket))
  }, [cur])
  const loaded = !!cur.loaded

  const save = async (on: boolean, list: (number | undefined)[], nb: number | undefined) => {
    setBusy(true)
    setMsg(undefined)
    try {
      // Trailing empty V5 buckets are left out; an empty one before a set one is refused below.
      let last = list.length
      while (last > 0 && list[last - 1] === undefined) last--
      const out = list.slice(0, last) as number[]
      props.onSaved(await App.SetChildAges(on, out, nb ?? null))
      setMsg(['ok', 'Saved'])
    } catch (e) {
      setMsg(['err', errorText(e)])
    }
    setBusy(false)
  }

  const parsed = ages.map(ageOf)
  const nb = ageOf(noBucket)
  let last = parsed.length
  while (last > 0 && parsed[last - 1] === undefined) last--
  const gap = parsed.slice(0, last).some((a) => a === undefined)
  const bad = parsed.some((a) => Number.isNaN(a)) || Number.isNaN(nb as number)
  const invalid = bad ? 'Each age is a whole number from 0 to 17.' : gap ? 'Fill each V5 bucket up to the last one set.' : ''

  return (
    <>
      <label
        className="n-check"
        title={
          loaded
            ? 'On: ages outside the OPERA Cloud buckets are sent as the nearest age that fits, and children in no V5 bucket get the age below. Each amended age is listed in Step 6 Verify. Off: ages are sent as the extract has them; an age outside the buckets stops the reservation in Check.'
            : 'Greyed out until the child buckets are loaded from OPERA Cloud (they are read once the connection test passes).'
        }
      >
        <input
          type="checkbox"
          checked={cur.amend}
          disabled={!loaded || busy}
          onChange={(e) => save(e.target.checked, cur.bucketAges ?? [], cur.noBucket ?? undefined)}
        />
        <span>Allow amending child ages from the extract</span>
      </label>
      {!loaded && <div className="n-dim">Available once the child buckets are loaded from OPERA Cloud.</div>}
      {loaded && !cur.amend && <div className="n-dim">Off: the extract's child ages are sent unchanged; an age outside the buckets is an error in Check, before posting.</div>}
      {cur.amend && (
        <>
          <div className="n-dim">Age sent for a child counted in a V5 bucket without an age (empty = {(cur.defaultAges ?? []).length > 0 ? 'the OPERA Cloud bucket maximum: ' + (cur.defaultAges ?? []).join(', ') : 'not set'}):</div>
          <div className="n-row" style={{ flexWrap: 'wrap', gap: 8 }}>
            {ages.map((v, i) => (
              <label key={i} style={{ width: 110 }}>
                <span>V5 bucket {i + 1}</span>
                <input
                  className="mono"
                  value={v}
                  title={cur.defaultAges && i < cur.defaultAges.length ? 'Empty: ' + cur.defaultAges[i] + ' (the OPERA Cloud bucket maximum)' : 'Empty: no age for this V5 bucket (a child counted in it is an error)'}
                  onChange={(e) => setAges(ages.map((a, j) => (j === i ? e.target.value : a)))}
                />
              </label>
            ))}
          </div>
          <label style={{ maxWidth: 360 }} title="Children counted without a V5 bucket and without an age. Empty: they are sent without an age, with a warning.">
            <span>Age for a child in no V5 bucket (empty = sent without an age)</span>
            <input className="mono" value={noBucket} onChange={(e) => setNoBucket(e.target.value)} />
          </label>
          <div className="n-row">
            <button type="button" className="n-btn primary" disabled={busy || !!invalid} onClick={() => save(true, parsed, nb)} title={invalid || 'Save the ages into the hotel settings'}>
              Save ages
            </button>
            {invalid && <span className="n-dim">{invalid}</span>}
          </div>
        </>
      )}
      {msg && <div className={'n-msg ' + msg[0]}>{msg[1]}</div>}
    </>
  )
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
      {cur && <AmendSwitch cur={cur} onSaved={setCur} />}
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
