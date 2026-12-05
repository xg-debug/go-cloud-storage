-- Apply to the dedicated AI service database before enabling the AI worker.
-- The worker's lease token prevents a process whose lease expired from
-- overwriting the result of a newer attempt.
CREATE TABLE IF NOT EXISTS ai_document (
    id VARCHAR(64) NOT NULL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    file_id VARCHAR(64) NOT NULL,
    file_version BIGINT NOT NULL,
    object_key VARCHAR(1024) NOT NULL,
    content_hash VARCHAR(128) NULL,
    mime_type VARCHAR(255) NULL,
    status VARCHAR(32) NOT NULL,
    chunk_count BIGINT NOT NULL DEFAULT 0,
    parser_version VARCHAR(128) NULL,
    embedding_model VARCHAR(255) NULL,
    last_error_code VARCHAR(128) NULL,
    attempts BIGINT NOT NULL DEFAULT 0,
    lease_token VARCHAR(64) NULL,
    next_attempt_at DATETIME(3) NULL,
    indexed_at DATETIME(3) NULL,
    created_at DATETIME(3) NOT NULL,
    updated_at DATETIME(3) NOT NULL,
    UNIQUE KEY idx_ai_document_file_version (file_id, file_version),
    INDEX idx_ai_document_user_updated (user_id, updated_at),
    INDEX idx_ai_document_status_retry (status, next_attempt_at)
);

CREATE TABLE IF NOT EXISTS event_inbox (
    id VARCHAR(64) NOT NULL PRIMARY KEY,
    created_at DATETIME(3) NOT NULL
);

CREATE TABLE IF NOT EXISTS event_outbox (
    id VARCHAR(64) NOT NULL PRIMARY KEY,
    payload LONGBLOB NOT NULL,
    created_at DATETIME(3) NOT NULL,
    delivered_at DATETIME(3) NULL,
    INDEX idx_event_outbox_delivered_at (delivered_at)
);
