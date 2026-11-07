//go:build bindings

package main

// bindingsBuild is true in the binary `wails generate module` and `wails build` run only to write
// the front end's bindings: it must not touch the working folder (no hotel setup copy).
const bindingsBuild = true
