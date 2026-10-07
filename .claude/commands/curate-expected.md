---
description: Build testdata/expected from legacy outputs, fixing the original tool's known bugs
argument-hint: <profile|reservation>
---
For every file in testdata/legacy/$1/, create testdata/expected/$1/<same name>.json:
start from the legacy body, then apply the "Known bugs" list in docs/build-plan.md
(drop empty-string codes, fix routing shape, remove re-posted memberships, etc.), replace
cloud profile IDs with {{profile:<v5 id>}} placeholders, and sort keys with 2-space indent.
Show me a summary of every change per file before writing anything. This is the only
command allowed to write to testdata/expected.
