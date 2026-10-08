# oxi2ohip — Claude Code + Go setup guide

A clean-room rebuild of the HRS PMS Migration Tool in Go: OPERA V5 OXI XML → OPERA Cloud via OHIP.
This guide takes you from an empty Windows machine to Claude Code building phase 0.
Total setup time: about 30 minutes.

---

## 1. Folder structure

```
D:\HRSMigration\oxi2ohip\
├─ README.md                 ← this guide
├─ CLAUDE.md                 ← shared rules; Claude Code reads it every session
├─ setup.ps1                 ← one-time setup script (step 3)
├─ .env.example              ← copy to .env and fill in UAT credentials
├─ .gitignore
├─ .claude\
│  ├─ settings.json          ← allowed / denied commands for Claude Code
│  └─ commands\              ← custom slash commands
│     ├─ phase.md            ← /phase go 2
│     ├─ fix-failing.md      ← /fix-failing go
│     ├─ check-mapping.md    ← /check-mapping
│     ├─ curate-expected.md  ← /curate-expected profile
│     └─ compare.md          ← /compare (only with the Python instance)
├─ docs\
│  ├─ reverse-engineering-report.md   ← how the original tool works + its bugs
│  ├─ build-plan.md          ← phases 0–9 with acceptance checks
│  ├─ cli-contract.md        ← the commands the tool must expose
│  ├─ ohip-operations.md     ← the only OHIP endpoints we call
│  ├─ decisions.md           ← decision log
│  └─ ohip-specs\            ← Oracle OHIP spec files (Swagger 2.0, property\v1\)
├─ mapping\                  ← 44 mapping JSON files (copied by setup.ps1)
├─ testdata\
│  ├─ README.md
│  ├─ samples\               ← masked OXI XML (created by setup.ps1)
│  ├─ legacy\                ← what the original tool posted (created by setup.ps1)
│  ├─ catalogue\             ← cloud catalogue snapshot (created in phase 3b)
│  └─ expected\              ← curated expected output (created in phases 4a/5a)
├─ tools\
│  ├─ export_golden.py       ← exports masked test cases from the old data.db
│  └─ compare.py             ← diffs Go vs Python vs expected
├─ go\                       ← the Go implementation
│  ├─ CLAUDE.md              ← Go stack, packages, commands
│  ├─ cmd\oxi2ohip\          ← CLI entry point
│  └─ internal\              ← config, auth, ohip, oxi, mapping, catalogue,
│                               transform, store, orchestrator, preflight, report
└─ python\                   ← optional second implementation
   └─ CLAUDE.md
```

How Claude Code uses these files:
- `CLAUDE.md` at the root is loaded at the start of every session.
- `go\CLAUDE.md` is loaded when Claude works on files inside `go\`.
- `.claude\settings.json` pre-approves safe commands (`go build`, `go test`, `git diff`…) and
  blocks reading `.env` and any `data.db`.
- `.claude\commands\*.md` become slash commands, for example `/phase go 1`.

---

## 2. Prerequisites

| Need | Why | Installed by setup.ps1? |
| --- | --- | --- |
| Windows 10 1809+ / 11, 4 GB RAM | Claude Code requirement | — |
| Claude Pro, Max, Team or Enterprise account | Claude Code login (free plan has no Claude Code) | — |
| Git for Windows | Go modules, version control, and Claude Code's Bash tool | Yes |
| Go 1.23+ | Compiler, tests | Yes |
| Claude Code | The coding agent | Yes |
| oapi-codegen | Generates OHIP clients | Yes |
| Python 3.11+ | Runs `tools\export_golden.py` (you already have it) | No |
| VS Code + Go extension (recommended) | Reading and reviewing the code | No: `winget install Microsoft.VisualStudioCode` |
| UAT OHIP credentials | Phase 1 onward | No |

You do **not** need a C compiler: the project uses pure-Go SQLite.

---

## 3. Install and prepare (one time)

1. Unzip this kit to `D:\HRSMigration\oxi2ohip`.
2. Open **PowerShell** (not as administrator) and run:

   ```powershell
   cd D:\HRSMigration\oxi2ohip
   Set-ExecutionPolicy -Scope Process Bypass
   .\setup.ps1 -Source "D:\HRSMigration\AmariPRD" -Anonymize
   ```

   `-Anonymize` replaces guest names, emails, phones, addresses and document numbers in the
   test data with consistent fake values. Card numbers are always masked (last 4 kept).
   Drop `-Anonymize` only if you need real names for debugging, and keep the repo private.

3. If the script says a tool is "not on PATH", close PowerShell, open a new window and run
   the same command again. It skips everything already done.

4. Check the summary at the end. You should see Go, Git, Claude Code, oapi-codegen,
   44 mapping files and about 40 profile and 40 reservation samples.

5. Fill in `.env` with your **UAT** credentials (Notepad is fine):

   ```
   OHIP_URL=https://<tenant>.hospitality-api.<region>.ocs.oc-test.com
   OHIP_CLIENT_ID=...
   OHIP_CLIENT_SECRET=...
   OHIP_APP_KEY=...
   OHIP_ENTERPRISE_ID=...
   OHIP_HOTEL_ID=...
   ```

6. The OHIP spec files (Swagger 2.0) are already in `docs\ohip-specs\property\v1\`. When Oracle
   publishes a newer version, replace that folder. Claude Code converts them to OpenAPI 3 and
   generates the API clients in phase 1b.
7. For card payments, ask the payment provider for a token file (`tokens.csv`, format in
   `docs\cli-contract.md`) and put it next to `.env`. It is gitignored. Without it, cards are
   not posted.

<details>
<summary>Manual install, if you prefer not to run the script</summary>

```powershell
winget install --id Git.Git -e
winget install --id GoLang.Go -e
irm https://claude.ai/install.ps1 | iex
# open a NEW PowerShell window, then:
claude --version
claude doctor
go version
go install github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@latest
Copy-Item D:\HRSMigration\AmariPRD\mapping\fidelio.5.0\*.json .\mapping\
python tools\export_golden.py --db D:\HRSMigration\AmariPRD\data\data.db --anonymize
cd go; go mod init oxi2ohip; go get modernc.org/sqlite@latest; cd ..
Copy-Item .env.example .env
git init -b main; git add .; git commit -m "Project skeleton"
```
</details>

---

## 4. First Claude Code session

1. Open a **new** PowerShell window and start Claude Code from the repository root:

   ```powershell
   cd D:\HRSMigration\oxi2ohip
   claude
   ```

   The first run opens your browser to log in. Approve trusting the folder when asked.

2. Check that it sees the project: type `/memory`. It should list `CLAUDE.md`.
   Type `/help` to see the custom commands (`/phase`, `/check-mapping`, …).

3. Ask for the overall plan first. Press **Shift+Tab** until the status line shows plan mode, then:

   ```
   Read CLAUDE.md, go/CLAUDE.md and all files in docs/. Summarise the project in 10 lines,
   list any contradictions or gaps you see in the docs, and propose changes to
   docs/build-plan.md if a phase is too big. Don't write code.
   ```

   Answer its questions. If you agree with plan changes, tell it to update `docs/build-plan.md`.

4. Leave plan mode (Shift+Tab) and start phase 0:

   ```
   /phase go 0
   ```

   It presents a plan, waits for your OK, implements, runs `go build` and `go test`, and
   finishes with a commit message. Then commit:

   ```powershell
   git add .
   git commit -m "<the message it suggested>"
   ```

---

## 5. The build loop (phases 1–9)

Repeat for each phase in `docs\build-plan.md`:

1. `/clear` — fresh context for the new phase (CLAUDE.md is re-read automatically).
2. `/phase go <n>` — it plans, waits for your OK, then builds.
3. Review the plan before approving. Push back if it touches files outside `go\`.
4. If tests fail and it gets stuck: `/fix-failing go`.
5. When the acceptance checks pass: review the diff (`git diff` or VS Code), then commit.
6. Tell it: "Mark phase n done in docs/build-plan.md", and commit that too.

Phase-specific notes:

| Phase | What you do |
| --- | --- |
| 1a | Make sure `.env` is filled. Run `go run ./cmd/oxi2ohip ping` yourself from `go\` to confirm UAT access |
| 1b | Review and approve the operation-ID updates to `docs\ohip-operations.md` |
| 3a | Run `/check-mapping` first. After 3a passes (it tests a frozen fixture copy), fix the mapping gaps it reports (commission code `18%`, duplicate language codes) in `mapping\` yourself or tell Claude to, explicitly |
| 3b | Review the catalogue snapshot before it is written to `testdata\catalogue\` |
| 4a | Run `/curate-expected profile` and review every change it proposes. These files define "correct" |
| 5a | Same with `/curate-expected reservation`. Check the routing shape and token placeholders carefully |
| 8a–8c | Post to UAT in small batches (10, then 100). Re-run once to prove no duplicates. Turn on the optional post-phases (`checkIn`, `combineShares`, `cancellationSync` in `settings.json`) only when you test them |
| 9 | Install Node LTS (`winget install OpenJS.NodeJS.LTS`) and Wails (`go install github.com/wailsapp/wails/v2/cmd/wails@latest`, then `wails doctor`) |

---

## 6. Useful Claude Code commands

| Command | Use |
| --- | --- |
| `/phase go <n>` | Start a build phase (custom) |
| `/fix-failing go` | Diagnose and fix failing tests (custom) |
| `/check-mapping` | Mapping gaps and conflicts report (custom) |
| `/curate-expected <profile\|reservation>` | Build expected golden files (custom) |
| `/clear` | Start a fresh context (do this between phases) |
| `/memory` | See or edit the loaded CLAUDE.md files |
| `/permissions` | See or change allowed commands |
| Shift+Tab | Cycle modes: normal → auto-accept edits → plan |
| Esc | Interrupt Claude; Esc twice to go back to an earlier message |
| `claude --continue` | Resume the last session after closing the window |

---

## 7. Optional: a second instance in Python

To build the Python version in parallel (see `python\CLAUDE.md`):

```powershell
winget install astral-sh.uv
cd D:\HRSMigration\oxi2ohip\python
uv init --package --name oxi2ohip
uv add lxml pydantic httpx tenacity typer
uv add --dev pytest mypy datamodel-code-generator
```

Open a second PowerShell window, `cd D:\HRSMigration\oxi2ohip`, run `claude`, and use
`/phase python <n>`. After each phase, run `/compare` (or `python tools\compare.py`) to diff
both implementations against `testdata\expected`. Each session uses its own usage allowance.

---

## 8. Safety rules (also enforced in CLAUDE.md)

- UAT only. Production URLs are refused unless `ALLOW_PRODUCTION=true` is set in `.env`.
- Never copy `data.db`, `general.cfg` or the original logs into this repository: they contain
  full card numbers and OHIP secrets.
- `.env` is git-ignored and blocked from Claude Code; keep it that way.
- Keep the git repository private, even with anonymized test data.

---

## 9. Troubleshooting

| Problem | Fix |
| --- | --- |
| `claude` / `go` not recognized | Open a new PowerShell window. Still failing: add `%USERPROFILE%\.local\bin` (Claude) or `%USERPROFILE%\go\bin` (Go tools) to the user PATH |
| `irm is not recognized` | You're in CMD. Use PowerShell |
| `running scripts is disabled` | Run `Set-ExecutionPolicy -Scope Process Bypass` in the same window first |
| `go mod download` hangs on the office network | `go env -w GOPROXY=https://proxy.golang.org,direct`; if it still fails, ask IT to allow proxy.golang.org and sum.golang.org |
| Claude Code runs PowerShell instead of Bash | Install Git for Windows, restart Claude Code |
| Claude Code asks permission for every command | Approve with "don't ask again", or add the command to `.claude\settings.json` |
| `export_golden.py` "Refusing to write…" | A card number was not masked. Report it; don't edit the check |
| Any install issue | `claude doctor` prints a diagnosis with suggested fixes |
