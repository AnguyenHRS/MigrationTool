// Empties dist before a build but keeps dist/.gitkeep, so `go build ./...` always finds the
// folder main.go embeds.
import { readdirSync, rmSync, mkdirSync } from 'node:fs'
import { join } from 'node:path'

const dist = 'dist'
mkdirSync(dist, { recursive: true })
for (const name of readdirSync(dist)) {
  if (name !== '.gitkeep') rmSync(join(dist, name), { recursive: true, force: true })
}
