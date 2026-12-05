-- Run against the user-service database before deploying the updated user-service.
-- No existing account or object data is modified. Development AutoMigrate also creates this table.
CREATE TABLE IF NOT EXISTS avatar_deletion (
    id VARCHAR(64) NOT NULL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    object_key VARCHAR(1024) NOT NULL,
    attempts BIGINT NOT NULL DEFAULT 0,
    next_attempt_at DATETIME(3) NOT NULL,
    INDEX idx_avatar_deletion_next_attempt_at (next_attempt_at)
);
