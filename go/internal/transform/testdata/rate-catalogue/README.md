# Rate test catalogue (phase 13a)

Test-only lists of the KIBKK1 codes the rate samples in `testdata/samples/rate/` use. The rate
golden test merges them into a copy of the shared `testdata/catalogue/` (built from another
property's mappings, which lacks them). This is not a mapping and not a UAT snapshot: live runs
always fetch the real catalogue, and the user completes the mapping.
