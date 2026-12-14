package extract

import (
	"database/sql"
	"time"

	go_ora "github.com/sijms/go-ora/v2"

	"oxi2ohip/internal/probe/config"
)

// OpenOracle opens the V5 database with the pure-Go driver go-ora (no Oracle client to
// install). The connection string holds the password, so it is never printed or logged.
// [Guess] go-ora against the hotels' Oracle version: test on a V5 test schema first.
func OpenOracle(c config.Config) (*sql.DB, Dialect, error) {
	if err := c.OracleReady(); err != nil {
		return nil, Dialect{}, err
	}
	url := go_ora.BuildUrl(c.OracleHost, c.OraclePort, c.OracleService, c.OracleUser, c.OraclePassword.Reveal(), nil)
	db, err := sql.Open("oracle", url)
	if err != nil {
		return nil, Dialect{}, err
	}
	db.SetMaxOpenConns(1) // one session, so the read-only transaction and the context stay together
	db.SetConnMaxLifetime(time.Hour)
	d := Oracle()
	if c.OracleInit == "pms_p" {
		// [Guess] the signature pms_p.initialize(user, password, resort), as used in OPERA 5 SQL
		// scripts; only switched on when the views return no rows without it.
		d.Init = "BEGIN pms_p.initialize(:1, :2, :3); END;"
		d.InitArgs = []any{c.OperaAppUser, c.OperaAppPassword.Reveal(), c.Resort}
	}
	return db, d, nil
}
