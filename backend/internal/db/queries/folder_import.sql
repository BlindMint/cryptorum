INSERT OR IGNORE INTO metadata_job(job_type,title,status,payload_json,created_at,dedupe_key)
VALUES('library_scan',?,'queued',?,?,?)
