---
description: Build testdata/expected from legacy outputs, fixing the original tool's known bugs
argument-hint: <profile|reservation>
---
For every sample in testdata/legacy/$0/, create the curated expected files in testdata/expected/$0/:
- profile: `<id>.json` from `<id>.post.json`.
- reservation: `<id>.json` (create body) from `<id>.post.json`, and `<id>.put.json` (update body:
  packages, block link, routing) from the legacy `<id>.put.json` when one exists.

Start from the legacy body, then:
1. Apply the "Known bugs" list in docs/build-plan.md: drop empty-string codes, fix the routing
   shape (one instruction per payee + folio window, billing codes only), and so on.
2. Profiles are created in one POST (docs/decisions.md): add memberships and preferences from
   the sample XML into the create body. The legacy create body lacks them because the original
   tool posted them later.
3. Replace cloud profile IDs with `{{profile:<v5 id>}}` placeholders, and card numbers with
   `{{token:<reservationId>:<last4>}}` placeholders (`cardOrToken: "Token"`).
4. Resolve codes against testdata/catalogue/ and mapping/ (rule 4); never invent a code.
5. Sort keys, 2-space indent, trailing newline.

Show me a summary of every change per file before writing anything. This is the only
command allowed to write to testdata/expected.
