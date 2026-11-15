SELECT id FROM metadata_job WHERE dedupe_key=? AND status IN ('queued','running','pausing','paused','cancelling')
