// Package drivers registers pure-Go SQL drivers (SQLite via modernc.org/sqlite,
// PostgreSQL via lib/pq, MySQL via go-sql-driver/mysql) with zero CGO.
package drivers

import (
	_ "github.com/go-sql-driver/mysql"
	_ "github.com/lib/pq"
	_ "modernc.org/sqlite"
)
