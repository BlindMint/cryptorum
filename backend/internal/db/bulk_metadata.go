package db

import _ "embed"

//go:embed queries/bulk_metadata_context.sql
var BulkMetadataContextSQL string

//go:embed queries/bulk_metadata_write.sql
var BulkMetadataWriteSQL string

//go:embed queries/bulk_metadata_status.sql
var BulkMetadataStatusSQL string

//go:embed queries/bulk_metadata_progress.sql
var BulkMetadataProgressSQL string
