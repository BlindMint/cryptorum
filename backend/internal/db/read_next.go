package db

import _ "embed"

// ReadNextBooksSQL has two trusted SQL substitutions: catalog visibility and
// library ownership. All request values must be bound as parameters.
//
//go:embed queries/read_next.sql
var ReadNextBooksSQL string

//go:embed queries/read_next_dismiss.sql
var DismissReadNextSQL string

//go:embed queries/read_next_restore.sql
var RestoreReadNextSQL string

//go:embed queries/read_next_dismissed_count.sql
var CountReadNextDismissalsSQL string

//go:embed queries/read_next_dismissed_book.sql
var ReadNextDismissedBookSQL string
