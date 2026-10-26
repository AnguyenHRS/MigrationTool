# OHIP request templates

Known-working request bodies, one file per operation ID (`<operationId>.jsonc`). The OHIP
Swagger specs are not reliable for body shape (decisions.md 2026-10-26: `postBillingCharges`
documents `charges` as an array; OPERA answered HTTP 500 until it was sent as one object), so a
write operation is built from a template before its first UAT post.

- Source: the hotel's own requests, or Oracle's Postman collections (the repo-root
  `hospitality-api-docs-*.zip`). Keep the file as received: `{{PLACEHOLDER}}` values and `//`
  comments are allowed (JSON with comments); the first comment lines say where it came from and
  whether it was verified on UAT.
- `python tools/ohip_op.py <operationId>` prints the API card: the spec, these templates, Oracle's
  samples, the differences between them and the known quirks. `--compare <request.json>` checks a
  body the tool built (a dry-run request file) against the template.
- Added by the user's decision; shared folder (hard rule 8): change it only with the user's OK.
