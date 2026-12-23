// Step 6 Verify for the casual user (phase 20q): the card's situation, the outcome line and the
// open checks in the order to fix them. Pure, so the screen only draws.
import type { monitor, ui } from '../../wailsjs/go/models'

export type VerifySituation = 'checking' | 'failed' | 'open' | 'ready' | 'marked' | 'waiting'

// The fix of one open check: the screen draws the button.
export type VerifyFix = 'post' | 'tracking' | 'availability' | 'read' | 'open' | 'ledger' | 'inhouse'

export interface OpenCheck {
  check: monitor.GateCheck
  fix: VerifyFix
  label: string // the button's text
  ledger?: string // fix 'ledger': the utility to open (phase 62c)
}

export function situation(r: ui.VerifyResult | undefined, busy: string, err: string, hotel: ui.HotelCard): VerifySituation {
  if (busy) return 'checking'
  if (err) return 'failed'
  if (!r) return 'waiting'
  if (!r.complete) return 'open'
  // A mark made before the last post needs a new mark (decisions.md 2026-11-09 (4)); so does one
  // made while steps were open, before the check "No open steps" existed (phase 21d).
  return hotel.completed && !verifyAgain(hotel) ? 'marked' : 'ready'
}

// verifyAgain: the hotel is marked complete but Verify should run again: a post started after
// the mark, or the job store holds open steps (the mark stays).
export function verifyAgain(hotel: ui.HotelCard): boolean {
  return !!hotel.completed && (hotel.postedSinceComplete || hotel.openSteps > 0)
}

// verifyAgainText says why a marked hotel is asked to verify again.
export function verifyAgainText(hotel: ui.HotelCard): string {
  if (hotel.postedSinceComplete) return 'a post started after that'
  return hotel.openSteps === 1 ? '1 post step is not done' : hotel.openSteps + ' post steps are not done'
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
      case 'open':
        out.push({ check: c, fix: 'open', label: 'Open steps' })
        break
      case 'posted':
        // Without an extract nothing can be counted: it is chosen in Reservation tracking.
        out.push(r.extract ? { check: c, fix: 'post', label: 'Go to Post' } : { check: c, fix: 'tracking', label: 'Reservation tracking' })
        break
      case 'ledgers': {
        const l = (r.ledgers ?? []).find((x) => !x.pass)
        out.push({ check: c, fix: 'ledger', ledger: l?.kind ?? 'guest-ledger', label: 'Go to ' + (l?.label ?? 'Guest ledger') })
        break
      }
      case 'inHouse':
        // An old read is fixed by reading again; everything else on In-house reservations.
        out.push(r.inHouse?.situation === 'stale' ? { check: c, fix: 'read', label: 'Read OPERA Cloud again' } : { check: c, fix: 'inhouse', label: 'In-house reservations' })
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

// inHouseActions is what can be decided on the guests in house (phase 62g). Only the differences
// of a comparison on a fresh read can be accepted; an acceptance that holds can be withdrawn.
export function inHouseActions(v: ui.InHouseView): { accept: boolean; withdraw: boolean } {
  return { accept: v.situation === 'differs', withdraw: !!v.reason }
}

// ledgerActions is what can be done with a ledger (phase 62c). Go refuses the rest too: only the
// differences of a comparison that still holds can be accepted. A ledger in use may be marked as
// not used, and the check then says why it is not.
export function ledgerActions(l: ui.LedgerView): { go: boolean; accept: boolean; notUsed: boolean; takeOff: boolean; withdraw: boolean } {
  return {
    go: true,
    accept: l.situation === 'differs',
    notUsed: ['notCompared', 'outdated', 'differs'].includes(l.situation),
    takeOff: l.situation === 'notUsed' || l.situation === 'inUse',
    withdraw: l.situation === 'accepted' || (l.situation === 'outdated' && !!l.reason),
  }
}

// ledgerDecision says what the hotel decided about a ledger. An acceptance only counts while the
// comparison holds; it counts again when the next one finds the same differences.
export function ledgerDecision(l: ui.LedgerView, at: string): string {
  if (!l.decidedAt) return ''
  if (l.notUsed) return 'Marked as not used ' + at
  return l.situation === 'accepted' ? 'Accepted ' + at : 'The acceptance of ' + at + ' does not count now'
}
