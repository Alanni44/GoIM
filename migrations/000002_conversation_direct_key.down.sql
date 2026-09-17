ALTER TABLE conversations
    DROP INDEX uq_conversations_direct_key,
    DROP COLUMN direct_key;
