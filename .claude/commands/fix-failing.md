---
description: Diagnose and fix failing tests in one implementation
argument-hint: <go|python>
---
Run the tests for $1 (see $1/CLAUDE.md). For each failure: show the failing assertion,
explain the root cause in one or two sentences, fix the code (never the golden files in
testdata/expected unless I say so), and re-run until green. Summarise the fixes at the end.
