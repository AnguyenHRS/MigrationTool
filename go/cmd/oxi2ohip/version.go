package main

// version is overridden at build time by build.ps1:
// go build -ldflags "-X main.version=<git describe>".
var version = "dev"
