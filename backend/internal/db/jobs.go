package db

import _ "embed"

//go:embed queries/job_summary.sql
var JobSummarySQL string

//go:embed queries/job_details_list.sql
var JobDetailsListSQL string
