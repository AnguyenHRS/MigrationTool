---
description: Show the API card of an OHIP operation (spec, templates, Oracle samples, differences, quirks) before building or posting its body
argument-hint: <operationId> [path of a built request to compare]
---
Run `python tools/ohip_op.py $0` from the repository root (add `--compare $1` when a second argument is
given: a dry-run request file the tool built). Then summarise for me, briefly:

1. **Status**: verified (hotel template in docs/ohip-templates/), Oracle sample, or spec only.
2. **Shape the body must have**, taken from the template, else the Oracle sample, never from the spec
   alone. List every "samples vs spec" difference (array vs object, number vs string, fields the spec
   lacks) and the fields every sample sends (treat them as required).
3. **Known quirks** from the docs that apply (limits, refused filters, trimmed references, ...).
4. With `--compare`: each structure difference of the built body, and whether it must be fixed before
   a UAT post.
5. **Next step**:
   - status "spec only": ask me for a working request first. If I have none, propose a probe plan:
     ONE small posting on a test record, ONE change per attempt, stop after two HTTP 500s, and never
     claim which field fixed it when several changed at once.
   - otherwise: what the UAT read-back must check after the post.

Do not change any file, do not call OHIP. Templates are added to docs/ohip-templates/ only with my OK.
