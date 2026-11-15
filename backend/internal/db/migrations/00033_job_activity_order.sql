-- +goose Up
-- Activity feeds order across all statuses. Avoid sorting large job reports.
CREATE INDEX idx_metadata_job_created_at ON metadata_job(created_at DESC, id DESC);

-- +goose Down
DROP INDEX idx_metadata_job_created_at;
