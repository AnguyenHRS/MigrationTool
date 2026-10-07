---
description: Compare Go and Python outputs against expected golden files
---
Run `python tools/compare.py` from the repository root and summarise the result as a table:
file, Go vs Python, Go vs expected, Python vs expected. For each mismatch, show the differing
JSON paths and say which implementation matches docs/reverse-engineering-report.md. Do not
change code; propose fixes and wait.
