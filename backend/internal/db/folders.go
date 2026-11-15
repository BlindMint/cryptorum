package db

import _ "embed"

//go:embed queries/folder_libraries.sql
var FolderLibrariesSQL string

//go:embed queries/folder_catalog.sql
var FolderCatalogSQL string

//go:embed queries/folder_import.sql
var FolderImportSQL string

//go:embed queries/folder_import_existing.sql
var FolderImportExistingSQL string
