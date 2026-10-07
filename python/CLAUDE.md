# Python implementation (python/) — optional second instance

Only build this if the user asks for the second implementation. It must expose the same
CLI as the Go build (../docs/cli-contract.md) so tools/compare.py can diff the outputs.

## Stack
- Python 3.12, project managed with `uv` (run everything via `uv run ...`).
- lxml for OXI XML; pydantic v2 in strict mode for OHIP models; httpx (async) + tenacity
  for API calls; sqlite3 (stdlib) for the job store; typer for the CLI.
- OHIP models generated with `datamodel-code-generator`, only for ../docs/ohip-operations.md.

## Commands (run from python/)
- Install: `uv sync`
- Test: `uv run pytest`
- Types: `uv run mypy --strict src` (must pass)
- Run: `uv run oxi2ohip <command> ...`

## Conventions
- Optional fields default to None and are excluded on dump (`exclude_none=True`), never "".
- JSON output: `json.dumps(obj, sort_keys=True, indent=2, ensure_ascii=False)`.
