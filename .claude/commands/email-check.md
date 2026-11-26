---
description: Check the e-mail addresses of an OXI export against RFC 5321/5322 and repair the safe ones (backup first)
argument-hint: <export folder or file.xml>
---
Check and repair the e-mail addresses in the OXI export `$ARGUMENTS` (phase 37g).

Rules that apply here:
- Offline only: `emails` never calls OHIP. Never post, validate online or touch OPERA Cloud from this skill.
- Never run it on `testdata/` or `mapping/` (the command refuses them anyway); never on a hotel's
  `Success/` or `Backup/` subfolder.
- Addresses are personal data. The command prints them partly (`a***@example.com`); do not open
  the XML files to read the full addresses, do not paste addresses into files, commits or
  messages to other services. Never read `.env`.
- Change files only with `emails fix --apply`, and only after the user said yes to the list you
  showed. It copies each file to `Backup\<name>-<time>.xml` first and changes only the e-mail bytes.
- Do not "correct" a typo hint (gmial.com) or an address without a safe fix yourself: list them
  for the user.

Steps (run from `go/`, with `go run` as the CLI; the built exe stops after one run here):

1. If `$ARGUMENTS` is empty, ask which export folder or file to check, and stop.
2. Check: `go run ./cmd/oxi2ohip emails check "<path>"` (exit 1 = findings, not a failure).
   Use `--json` when there are many rows and you need to count them.
3. Report to the user, grouped:
   - **Safe fix** (by problem: comma or semicolon in the domain, spaces, `Name <a@b>`, mailto:,
     several addresses in one field — the first is kept, stray dots, upper-case domain): count
     and the rows (file, field, partly shown value → fix).
   - **Check by hand** (no @, two @, no dot in the domain, a character not allowed before the @,
     non-ASCII, too long): count and rows; say what is wrong with each.
   - **Likely typos** (`did you mean …`): never changed by the tool.
   The RFC rules behind them: RFC 5322 addr-spec (dot-atom or quoted local part; domain of
   letters, digits, hyphens and dots, or `[IPv4]` / `[IPv6:…]`); RFC 5321 limits (64 before the
   @, 255 domain, 254 in all, labels 1–63 without a leading or trailing hyphen).
4. If there are safe fixes, show the preview: `go run ./cmd/oxi2ohip emails fix "<path>"` (no
   `--apply`: nothing changes) and ask: "Apply these N fixes? Each file is backed up first."
   Wait for the user's yes.
5. On yes: `go run ./cmd/oxi2ohip emails fix "<path>" --apply`. Report the files changed and their
   backups, and any file refused (with its reason).
6. Check again with step 2: the safe-fix group must be empty. Suggest offline Validate
   (`go run ./cmd/oxi2ohip validate "<path>" --offline`, or Step 2 Check in the app) to see
   the remaining "invalid email address" / "e-mail not valid (RFC 5321/5322)" warnings.
7. For the by-hand and typo rows, tell the user they can fix them in the file, or in the app's
   AI assistant with full XML access (check_emails, fix_emails, propose_xml_change).
