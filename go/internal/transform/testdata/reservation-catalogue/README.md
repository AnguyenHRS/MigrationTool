# Reservation test catalogue (phase 17b)

Test-only list of the OGP package codes the reservation samples in `testdata/samples/reservation/`
use as stand-alone packages (V5 `Services`). The reservation golden test merges it into a copy of
the shared `testdata/catalogue/` (built from another property's mappings, which lacks them), as the
rate and package tests do. This is not a mapping and not a UAT snapshot: live runs always fetch
the real catalogue, and the user completes the mapping (`TAX-AA2` is not in `mapping/`).
