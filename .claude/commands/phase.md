---
description: Start a build phase for one implementation (e.g. /phase go 2)
argument-hint: <go|python> <phase number>
---
Start phase $1 of docs/build-plan.md for the $0 implementation.

1. Read CLAUDE.md, $0/CLAUDE.md, docs/build-plan.md (phase $1 row and the known-bugs list)
   and the sections of docs/reverse-engineering-report.md that this phase needs.
2. Present a short plan: files to create or change, tests to add, and how you will prove
   each acceptance check. For every OHIP write operation the phase adds, run `/ohip-op <operationId>`
   and say which template or Oracle sample the body follows (or that none exists and ask me for one).
   Wait for my approval before writing code.
3. Implement only phase $1, inside $0/. Do not edit mapping/, testdata/, docs/ or tools/.
4. Run the build, tests, vet/format (or pytest/mypy for python) until everything passes.
5. Finish with: what changed, the acceptance checks and their results, open questions,
   and a one-line commit message. Mark the phase [x] in docs/build-plan.md only after I confirm.
