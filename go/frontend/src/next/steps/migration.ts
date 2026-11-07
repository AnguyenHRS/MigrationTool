// The state the migration steps share (phase 20c): the export folder, the hotel's Post gate for
// that folder, the last connection test and mapping check, and the post options chosen in
// Review (Step 5 posts with the same ones). The step bar is drawn from it.
import { useEffect, useState } from 'react'
import { App, Result } from '../../api'
import { ui } from '../../wailsjs/go/models'

export interface Migration {
  folder: string
  setFolder: (f: string) => void
  gate?: ui.Gate
  refreshGate: () => Promise<void>
  test?: Result // the last Test connection
  setTest: (r?: Result) => void
  mapCheck?: Result // the last mapping check
  setMapCheck: (r?: Result) => void
  choice: ui.PostChoice
  setChoice: React.Dispatch<React.SetStateAction<ui.PostChoice>>
  dryCancel?: boolean // the Cancel reservations choice of the last dry run
  setDryCancel: (b?: boolean) => void
}

export function useMigration(hotelKey: string | undefined): Migration {
  const [folder, setFolder] = useState('')
  const [loaded, setLoaded] = useState(false)
  const [gate, setGate] = useState<ui.Gate>()
  const [test, setTest] = useState<Result>()
  const [mapCheck, setMapCheck] = useState<Result>()
  const [choice, setChoice] = useState<ui.PostChoice>({ checkIn: false, combineShares: false, cancellationSync: false, updateChangedRecords: false } as ui.PostChoice)
  const [dryCancel, setDryCancel] = useState<boolean>()

  // Another hotel: its own saved folder and UpdateYN, and nothing of the last hotel's results.
  useEffect(() => {
    setLoaded(false)
    setTest(undefined)
    setMapCheck(undefined)
    setDryCancel(undefined)
    setGate(undefined)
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
  // current layout, so the folder is there again on the next start.
  useEffect(() => {
    if (!loaded) return
    const t = setTimeout(() => App.SetExportFolder(folder).catch(() => undefined), 500)
    return () => clearTimeout(t)
  }, [folder, loaded])

  const refreshGate = async () => {
    if (!folder) {
      setGate(undefined)
      return
    }
    try {
      setGate(await App.PostGate(folder))
    } catch {
      setGate(undefined)
    }
  }
  useEffect(() => {
    if (loaded) refreshGate()
  }, [folder, loaded])

  return { folder, setFolder, gate, refreshGate, test, setTest, mapCheck, setMapCheck, choice, setChoice, dryCancel, setDryCancel }
}
