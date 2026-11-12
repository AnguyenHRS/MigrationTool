// Step 6 Verify for the casual user (phase 20q): the card's situation, the outcome line and the
// open checks in the order to fix them. Pure, so the screen only draws.
import type { monitor, ui } from '../../wailsjs/go/models'

export type VerifySituation = 'checking' | 'failed' | 'open' | 'ready' | 'marked' | 'waiting'

// The fix of one open check: the screen draws the button.
export type VerifyFix = 'post' | 'tracking' | 'availability' | 'read'

export interface OpenCheck {
  check: monitor.GateCheck
  fix: VerifyFix
  label: string // the button's text
}

export function situation(r: ui.VerifyResult | undefined, busy: string, err: string, hotel: ui.HotelCard): VerifySituation {
  if (busy) return 'checking'
  if (err) return 'failed'
  if (!r) return 'waiting'
  if (!r.complete) return 'open'
  // A mark made before the last post needs a new mark (decisions.md 2026-11-09 (4)).
  return hotel.completed && !hotel.postedSinceComplete ? 'marked' : 'ready'
}

// openChecks lists the checks that do not pass, the read of OPERA Cloud first: the other checks
// are decided on that read, so they may pass once it is new.
export function openChecks(r: ui.VerifyResult): OpenCheck[] {
  const out: OpenCheck[] = []
  for (const c of r.checks) {
    if (c.pass) continue
    switch (c.id) {
      case 'fresh':
        out.push({ check: c, fix: 'read', label: 'Read OPERA Cloud again' })
        break
      case 'posted':
        // Without an extract nothing can be counted: it is chosen in Reservation tracking.
        out.push(r.extract ? { check: c, fix: 'post', label: 'Go to Post' } : { check: c, fix: 'tracking', label: 'Reservation tracking' })
        break
      default:
        out.push({ check: c, fix: c.link === 'tracking' ? 'tracking' : 'availability', label: c.link === 'tracking' ? 'Reservation tracking' : 'Availability balance' })
    }
  }
  return out.sort((a, b) => Number(b.fix === 'read') - Number(a.fix === 'read'))
}

export function outcome(r: ui.VerifyResult): string {
  const open = r.checks.filter((c) => !c.pass).length
  return open === 0 ? 'Every check passes' : open + ' of ' + r.checks.length + ' checks open'
}
