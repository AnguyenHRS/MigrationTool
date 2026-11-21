// Package crashtest is the crash-test harness of phase 32c. Its test runs `post` in a child
// process against a fake OPERA Cloud, kills it at fixed points, runs it again and checks that
// nothing was created twice and nothing was lost. It needs the build tag crashtest:
//
//	go test -tags crashtest ./internal/crashtest
//
// The tag also turns on the crash points of internal/crashpoint; a normal build has none.
package crashtest
