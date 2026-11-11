// The state the migration steps share (phase 20c): the export folder, the hotel's Post gate for
// that folder, the last connection test and mapping check, the post options chosen in Review
// (Step 5 posts with the same ones) and the folder's last dry run and post (20d). The step bar
// is drawn from it.
import { useEffect, useRef, useState } from 'react'
import { App, errorText, Result } from '../../api'
import { ui } from '../../wailsjs/go/models'

export interface Migration {
  // folder is the export folder Go accepted (phase 20v: inside the hotel folder); every step
  // reads it. folderText is what the field shows (typed or picked); folderError says why Go
  // refused it, and folder stays '' until a folder is accepted.
  folder: string
  folderText: string
  folderError: string
  setFolder: (f: string) => void
  gate?: ui.Gate
  refreshGate: () => Promise<void>
  test?: Result // the last Test connection
  setTest: (r?: Result) => void
  // The connection test of Step 1 (phase 20l) runs by itself once per hotel: testFor is the
  // hotel key of the last attempt (set before it starts, so a failure waits for Test again or
  // a credentials save), testErr a call that was refused (e.g. another task is running).
  testing: boolean
  testErr: string
  testFor: string
  runTest: (hotelKey: string) => Promise<void>
  forgetTest: () => void
  mapCheck?: Result // the last mapping check
  setMapCheck: (r?: Result) => void
  choice: ui.PostChoice
  setChoice: React.Dispatch<React.SetStateAction<ui.PostChoice>>
  dryCancel?: boolean // the Cancel reservations choice of the last dry run
  setDryCancel: (b?: boolean) => void
  post?: ui.PostState // the folder's last dry run and Step 5 post (saved with the hotel)
  refreshPost: () => Promise<void>
  // round counts the rounds (phase 20u): endRound reads the gate and the post state again, then
  // adds 1. It runs when a post ends and when the folder or hotel changes; the screens drop the
  // results of the round before and the shell reloads the hotel card.
  round: number
  endRound: () => Promise<void>
}

export function useMigration(hotelKey: string | undefined): Migration {
  const [folder, setAccepted] = useState('')
  const [folderText, setFolder] = useState('')
  const [folderError, setFolderError] = useState('')
  const [loaded, setLoaded] = useState(false)
  const [gate, setGate] = useState<ui.Gate>()
  const [test, setTest] = useState<Result>()
  const [testing, setTesting] = useState(false)
  const [testErr, setTestErr] = useState('')
  const [testFor, setTestFor] = useState('')
  const [mapCheck, setMapCheck] = useState<Result>()
  const [choice, setChoice] = useState<ui.PostChoice>({ checkIn: false, combineShares: false, cancellationSync: false, updateChangedRecords: false } as ui.PostChoice)
  const [dryCancel, setDryCancel] = useState<boolean>()
  const [post, setPost] = useState<ui.PostState>()
  const [round, setRound] = useState(0)

  // Another hotel: its own saved folder and UpdateYN, and nothing of the last hotel's results.
  useEffect(() => {
    setLoaded(false)
    setTest(undefined)
    setTestErr('')
    setTestFor('')
    setMapCheck(undefined)
    setDryCancel(undefined)
    setGate(undefined)
    setPost(undefined)
    setAccepted('')
    setFolderError('')
    if (!hotelKey) return
    App.ExportFolder()
      .then((f) => setFolder(f ?? ''))
      .catch(() => setFolder(''))
      .finally(() => setLoaded(true))
    App.UpdateChanged()
      .then((v) => setChoice((c) => ({ ...c, updateChangedRecords: v }) as ui.PostChoice))
      .catch(() => undefined)
  }, [hotelKey])
  // Saved as soon as it is chosen (typing: half a second after the last key), as in the
  // current layout, so the folder is there again on the next start. Go refuses a folder outside
  // the hotel folder and does not save it; the steps then read "No folder". A reply that comes
  // after the field changed again is dropped.
  useEffect(() => {
    if (!loaded) return
    let stale = false
    const t = setTimeout(() => {
      App.SetExportFolder(folderText)
        .then(() => {
          if (stale) return
          setAccepted(folderText.trim())
          setFolderError('')
        })
        .catch((e) => {
          if (stale) return
          setAccepted('')
          setFolderError(errorText(e))
        })
    }, 500)
    return () => {
      stale = true
      clearTimeout(t)
    }
  }, [folderText, loaded])

  const readGate = async (): Promise<ui.Gate | undefined> => {
    if (!folder) return undefined
    try {
      return await App.PostGate(folder)
    } catch {
      return undefined
    }
  }
  const refreshGate = async () => setGate(await readGate())
  const refreshPost = async () => {
    if (!folder) {
      setPost(undefined)
      return
    }
    try {
      setPost(await App.PostState(folder))
    } catch {
      setPost(undefined)
    }
  }
  // A gate that holds no dry run any more (the round ended in Go, or another folder) leaves no
  // Cancel reservations choice behind to block Review's Next.
  const endRound = async () => {
    const g = await readGate()
    setGate(g)
    if (!g?.dryRun) setDryCancel(undefined)
    await refreshPost()
    setRound((r) => r + 1)
  }
  useEffect(() => {
    if (loaded) endRound()
  }, [folder, loaded])

  // runTest is read-only (a token and the business date). A second call while one runs does
  // nothing; the ref holds across the renders in between.
  // A reply that comes after another hotel was opened is dropped.
  const runningTest = useRef(false)
  const hotelNow = useRef(hotelKey)
  hotelNow.current = hotelKey
  const runTest = async (key: string) => {
    if (runningTest.current) return
    runningTest.current = true
    setTestFor(key)
    setTesting(true)
    setTestErr('')
    setTest(undefined)
    try {
      const r = await App.TestConnection()
      if (hotelNow.current === key) setTest(r)
    } catch (e) {
      if (hotelNow.current === key) setTestErr(errorText(e))
    }
    setTesting(false)
    runningTest.current = false
  }
  const forgetTest = () => {
    setTest(undefined)
    setTestErr('')
    setTestFor('')
  }

  return { folder, folderText, folderError, setFolder, gate, refreshGate, test, setTest, testing, testErr, testFor, runTest, forgetTest, mapCheck, setMapCheck, choice, setChoice, dryCancel, setDryCancel, post, refreshPost, round, endRound }
}
