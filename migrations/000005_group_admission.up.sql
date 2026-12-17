ALTER TABLE conversation_members ADD COLUMN history_after_sequence BIGINT UNSIGNED NOT NULL DEFAULT 0;

CREATE TABLE group_invitations (
 id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
 conversation_id BIGINT UNSIGNED NOT NULL,
 inviter_id BIGINT UNSIGNED NOT NULL,
 invitee_id BIGINT UNSIGNED NOT NULL,
 status VARCHAR(16) NOT NULL DEFAULT 'PENDING',
 created_at TIMESTAMP(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 PRIMARY KEY (id),
 UNIQUE KEY uq_group_invitee (conversation_id, invitee_id),
 KEY idx_invitee_pending (invitee_id, status, id),
 CONSTRAINT fk_invitation_conversation FOREIGN KEY (conversation_id) REFERENCES conversations(id),
 CONSTRAINT fk_invitation_inviter FOREIGN KEY (inviter_id) REFERENCES users(id),
 CONSTRAINT fk_invitation_invitee FOREIGN KEY (invitee_id) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
