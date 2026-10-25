# Package test catalogue (phase 15a)

Test-only list of the EH transaction codes the package samples in `testdata/samples/package/`
use. The package golden test merges it into a copy of the shared `testdata/catalogue/` (built
from another property's mappings, which lacks them), as the rate test does with
`rate-catalogue/`. This is not a mapping and not a UAT snapshot: live runs always fetch the
real catalogue, and the user completes the mapping.
