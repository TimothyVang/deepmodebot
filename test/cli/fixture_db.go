// Written by hand, not translated.

package main

import "github.com/TimothyVang/deepmodebot/internal/dmb"

var (
	FixtureDbOpen     = dmb.SqliteOpen
	FixtureDbClose    = dmb.SqliteClose
	FixtureDbExec     = dmb.SqliteExec
	FixtureDbPrepare  = dmb.SqlitePrepare
	FixtureDbStep     = dmb.SqliteStep
	FixtureDbFinalize = dmb.SqliteFinalize
	FixtureDbText     = dmb.SqliteText
	FixtureDbSize     = dmb.SqliteSize
)
