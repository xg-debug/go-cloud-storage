-- Apply to the dedicated AI service database before enabling on-demand AI summaries.
CREATE TABLE IF NOT EXISTS ai_document_summary (
    id VARCHAR(64) NOT NULL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    file_id VARCHAR(64) NOT NULL,
    file_version BIGINT NOT NULL,
    content_hash VARCHAR(128) NULL,
    summary TEXT NOT NULL,
    key_points TEXT NOT NULL,
    model VARCHAR(255) NULL,
    created_at DATETIME(3) NOT NULL,
    updated_at DATETIME(3) NOT NULL,
    UNIQUE KEY idx_ai_summary_file_version (file_id, file_version),
    INDEX idx_ai_summary_user_updated (user_id, updated_at)
);
