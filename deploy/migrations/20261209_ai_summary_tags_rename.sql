-- Extend ai_document_summary with smart tags and suggested filename for M2.
ALTER TABLE ai_document_summary
    ADD COLUMN tags TEXT NULL AFTER key_points,
    ADD COLUMN suggested_name VARCHAR(255) NOT NULL DEFAULT '' AFTER tags;
