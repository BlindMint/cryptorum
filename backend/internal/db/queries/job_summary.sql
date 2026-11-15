SELECT id, job_type, title, status,
       CASE WHEN json_valid(payload_json) THEN json_object(
           'library_id', json_extract(payload_json, '$.library_id'),
           'library_name', json_extract(payload_json, '$.library_name')
       ) ELSE NULL END AS payload_json,
       NULL AS result_json,
       total_items, completed_items, failed_items, COALESCE(error, ''),
       created_at, started_at, completed_at, cancel_requested_at
FROM metadata_job
