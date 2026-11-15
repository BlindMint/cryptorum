SELECT id, job_type, title, status, payload_json, result_json,
       total_items, completed_items, failed_items, COALESCE(error, ''),
       created_at, started_at, completed_at, cancel_requested_at
FROM metadata_job
