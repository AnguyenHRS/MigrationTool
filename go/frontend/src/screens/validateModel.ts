// ignoreReason matches the warnings that make a file Ignore: a stay that is over and a package
// with no detail left (phase 37k). "/not migrated/" alone also matched the general "not read by
// the tool: this data is not migrated", which says nothing about the outcome.
export const ignoreReason = /\(Ignore\)|no package detail left to migrate/
