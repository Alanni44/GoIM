ALTER TABLE conversations
    ADD COLUMN direct_key VARCHAR(64) NULL AFTER type,
    ADD UNIQUE KEY uq_conversations_direct_key (direct_key);
