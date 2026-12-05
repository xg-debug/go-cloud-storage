-- Apply to the user-service database before deploying the email worker.
CREATE TABLE IF NOT EXISTS reset_email_job (
    id VARCHAR(64) NOT NULL PRIMARY KEY,
    token_id BIGINT NOT NULL,
    attempts BIGINT NOT NULL DEFAULT 0,
    failed BOOLEAN NOT NULL DEFAULT FALSE,
    next_attempt_at DATETIME(3) NOT NULL,
    UNIQUE KEY idx_reset_email_job_token_id (token_id),
    INDEX idx_reset_email_due (failed, next_attempt_at)
);
