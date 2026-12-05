// The Post gate belongs to one hotel and one folder (phase 56c). Before 56c the steps kept the
// last folder's gate while the new folder's PostGate still hashed its files, so Check (and
// Review's dry run) started by themselves on the old answer, and the card reading and the file
// hashing read the disk at once (PDXSIN-PRD, 2026-12-03: PostGate 4 min 13 s beside 6 min 16 s of
// cards). Pure, so `npm test` checks it without the app (gateModel.test.ts).

// The fields of ui.Gate the steps decide on.
export interface GateLike {
  validated: boolean
  dryRun: boolean
  files: number
}

// A gate with the hotel and folder it was asked for.
export interface Tagged<G> {
  key: string
  gate?: G
}

export const gateKey = (hotelKey: string | undefined, folder: string) => (hotelKey ?? '') + '|' + folder

// gateFor is the gate the steps see: only one asked for the hotel and folder open now. After a
// change of either there is none until the new one arrives, so nothing starts on the old answer.
export function gateFor<G>(t: Tagged<G> | undefined, key: string): G | undefined {
  return t && t.key === key ? t.gate : undefined
}

// takeAnswer: an answer asked for another hotel or folder than the one open now came late and is
// dropped.
export const takeAnswer = (askedKey: string, nowKey: string) => askedKey === nowKey

// The state a step's start by itself depends on (Check and Review).
export interface AutoState<G extends GateLike> {
  active: boolean // the step is open
  folder: string
  gate?: G // gateFor: the gate of this hotel and folder, or none yet
  busy: boolean // this step runs something
  otherTask: boolean // another step or the connection test runs (Go runs one command at a time)
  autoFor: string // folder and round of this step's last run
  autoKey: string // folder and round now
}

// shouldAutoCheck: Step 2 Check starts by itself once per folder and round, only on this folder's
// gate, when no check holds and the folder has XML files.
export function shouldAutoCheck<G extends GateLike>(s: AutoState<G>): boolean {
  if (!s.active || !s.folder || !s.gate || s.busy || s.otherTask) return false
  return !s.gate.validated && s.gate.files !== 0 && s.autoFor !== s.autoKey
}

// shouldAutoDryRun: Step 4 Review's dry run starts by itself once per folder and round, only on
// this folder's gate, when the online check holds, no dry run holds and the options fit.
export function shouldAutoDryRun<G extends GateLike>(s: AutoState<G> & { planChange: string }): boolean {
  if (!s.active || !s.folder || !s.gate || s.busy || s.otherTask) return false
  return s.gate.validated && !s.gate.dryRun && s.gate.files !== 0 && !s.planChange && s.autoFor !== s.autoKey
}
