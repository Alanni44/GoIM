ALTER TABLE outbox_events ADD INDEX idx_outbox_key_order (topic, event_key, published_at, id);
