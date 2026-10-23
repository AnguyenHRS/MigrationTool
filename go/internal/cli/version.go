package cli

// version is overridden at build time by build.ps1:
// go build -ldflags "-X oxi2ohip/internal/cli.version=<git describe>".
var version = "dev"
