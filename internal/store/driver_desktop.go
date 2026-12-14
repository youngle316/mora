//go:build !ios

package store

import _ "modernc.org/sqlite"

const sqliteDriverName = "sqlite"
