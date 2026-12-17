package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"goim/internal/conversation"
)

// ConversationMemberRepository persists conversations, members, and history.
type ConversationMemberRepository struct {
	db *sql.DB
}

func NewConversationMemberRepository(db *sql.DB) *ConversationMemberRepository {
	return &ConversationMemberRepository{db: db}
}

func (r *ConversationMemberRepository) FindOrCreateDirect(ctx context.Context, directKey string, userID, peerID uint64) (conversation.Conversation, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return conversation.Conversation{}, fmt.Errorf("begin direct conversation: %w", err)
	}
	defer tx.Rollback()

	result, err := tx.ExecContext(ctx, `
		INSERT INTO conversations (type, direct_key) VALUES (?, ?)
		ON DUPLICATE KEY UPDATE id = LAST_INSERT_ID(id)`, conversation.TypeDirect, directKey)
	if err != nil {
		return conversation.Conversation{}, fmt.Errorf("create direct conversation: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil || id <= 0 {
		return conversation.Conversation{}, fmt.Errorf("read direct conversation ID: %w", err)
	}
	conversationID := uint64(id)
	for _, memberID := range []uint64{userID, peerID} {
		if _, err := tx.ExecContext(ctx,
			"INSERT IGNORE INTO conversation_members (conversation_id, user_id, role) VALUES (?, ?, ?)",
			conversationID, memberID, conversation.RoleMember,
		); err != nil {
			return conversation.Conversation{}, fmt.Errorf("add direct conversation member: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return conversation.Conversation{}, fmt.Errorf("commit direct conversation: %w", err)
	}
	return conversation.Conversation{ID: conversationID, Type: conversation.TypeDirect, DirectKey: directKey}, nil
}

func (r *ConversationMemberRepository) CreateGroup(ctx context.Context, ownerID uint64, memberIDs []uint64) (conversation.Conversation, error) {
	if len(memberIDs) >= conversation.MaxGroupMembers {
		return conversation.Conversation{}, conversation.ErrGroupFull
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return conversation.Conversation{}, fmt.Errorf("begin group: %w", err)
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "INSERT INTO conversations (type) VALUES (?)", conversation.TypeGroup)
	if err != nil {
		return conversation.Conversation{}, fmt.Errorf("create group: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil || id <= 0 {
		return conversation.Conversation{}, fmt.Errorf("read group ID: %w", err)
	}
	conversationID := uint64(id)
	members := append([]uint64{ownerID}, memberIDs...)
	for index, memberID := range members {
		if index >= conversation.ConsentThreshold {
			if _, err := tx.ExecContext(ctx, "INSERT INTO group_invitations (conversation_id, inviter_id, invitee_id) VALUES (?, ?, ?)", conversationID, ownerID, memberID); err != nil {
				return conversation.Conversation{}, fmt.Errorf("invite group member: %w", err)
			}
			continue
		}
		role := conversation.RoleMember
		if index == 0 {
			role = conversation.RoleAdmin
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO conversation_members (conversation_id, user_id, role) VALUES (?, ?, ?)",
			conversationID, memberID, role,
		); err != nil {
			return conversation.Conversation{}, fmt.Errorf("add group member: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return conversation.Conversation{}, fmt.Errorf("commit group: %w", err)
	}
	return conversation.Conversation{ID: conversationID, Type: conversation.TypeGroup}, nil
}

func (r *ConversationMemberRepository) Conversation(ctx context.Context, conversationID uint64) (conversation.Conversation, error) {
	var value conversation.Conversation
	err := r.db.QueryRowContext(ctx,
		"SELECT id, type, COALESCE(direct_key, ''), max_sequence, created_at FROM conversations WHERE id = ?",
		conversationID,
	).Scan(&value.ID, &value.Type, &value.DirectKey, &value.MaxSequence, &value.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return conversation.Conversation{}, conversation.ErrConversationNotFound
	}
	if err != nil {
		return conversation.Conversation{}, fmt.Errorf("find conversation: %w", err)
	}
	return value, nil
}

func (r *ConversationMemberRepository) MemberRole(ctx context.Context, conversationID, userID uint64) (conversation.Role, error) {
	var role conversation.Role
	err := r.db.QueryRowContext(ctx,
		"SELECT role FROM conversation_members WHERE conversation_id = ? AND user_id = ?", conversationID, userID,
	).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", conversation.ErrNotMember
	}
	if err != nil {
		return "", fmt.Errorf("find conversation member: %w", err)
	}
	return role, nil
}

func (r *ConversationMemberRepository) MemberHistoryBoundary(ctx context.Context, conversationID, userID uint64) (uint64, error) {
	var boundary uint64
	err := r.db.QueryRowContext(ctx, "SELECT history_after_sequence FROM conversation_members WHERE conversation_id=? AND user_id=?", conversationID, userID).Scan(&boundary)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, conversation.ErrNotMember
	}
	return boundary, err
}

func (r *ConversationMemberRepository) ListMessages(ctx context.Context, conversationID, after uint64, limit int) ([]conversation.Message, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, conversation_id, sequence, sender_id, content, created_at
		FROM messages
		WHERE conversation_id = ? AND sequence > ?
		ORDER BY sequence ASC
		LIMIT ?`, conversationID, after, limit)
	if err != nil {
		return nil, fmt.Errorf("list conversation messages: %w", err)
	}
	defer rows.Close()
	var messages []conversation.Message
	for rows.Next() {
		var message conversation.Message
		if err := rows.Scan(&message.ID, &message.ConversationID, &message.Sequence, &message.SenderID, &message.Content, &message.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan conversation message: %w", err)
		}
		messages = append(messages, message)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate conversation messages: %w", err)
	}
	return messages, nil
}

func (r *ConversationMemberRepository) UpdateLastReadSequence(ctx context.Context, conversationID, userID, sequence uint64) (uint64, error) {
	if _, err := r.db.ExecContext(ctx,
		"UPDATE conversation_members SET last_read_sequence = GREATEST(last_read_sequence, ?) WHERE conversation_id = ? AND user_id = ?",
		sequence, conversationID, userID,
	); err != nil {
		return 0, fmt.Errorf("update last read sequence: %w", err)
	}
	var stored uint64
	err := r.db.QueryRowContext(ctx,
		"SELECT last_read_sequence FROM conversation_members WHERE conversation_id = ? AND user_id = ?",
		conversationID, userID,
	).Scan(&stored)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, conversation.ErrNotMember
	}
	if err != nil {
		return 0, fmt.Errorf("read last read sequence: %w", err)
	}
	return stored, nil
}

func (r *ConversationMemberRepository) ReadState(ctx context.Context, conversationID uint64) (conversation.ReadState, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT c.max_sequence, cm.user_id, cm.last_read_sequence
		FROM conversations c
		JOIN conversation_members cm ON cm.conversation_id = c.id
		WHERE c.id = ?
		ORDER BY cm.user_id ASC`, conversationID)
	if err != nil {
		return conversation.ReadState{}, fmt.Errorf("query conversation read state: %w", err)
	}
	defer rows.Close()

	state := conversation.ReadState{ConversationID: conversationID}
	for rows.Next() {
		var member conversation.MemberReadState
		if err := rows.Scan(&state.MaxSequence, &member.UserID, &member.LastReadSequence); err != nil {
			return conversation.ReadState{}, fmt.Errorf("scan conversation read state: %w", err)
		}
		state.Members = append(state.Members, member)
	}
	if err := rows.Err(); err != nil {
		return conversation.ReadState{}, fmt.Errorf("iterate conversation read state: %w", err)
	}
	if len(state.Members) == 0 {
		return conversation.ReadState{}, conversation.ErrConversationNotFound
	}
	return state, nil
}

var _ conversation.Repository = (*ConversationMemberRepository)(nil)

func (r *ConversationMemberRepository) ListUserConversations(ctx context.Context, userID uint64) ([]conversation.Summary, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT c.id, c.type, c.max_sequence, mine.last_read_sequence,
 COALESCE(peer.user_id, 0), COALESCE(u.display_name, '')
 FROM conversation_members mine JOIN conversations c ON c.id = mine.conversation_id
 LEFT JOIN conversation_members peer ON peer.conversation_id = c.id AND peer.user_id <> mine.user_id AND c.type = 'DIRECT'
 LEFT JOIN users u ON u.id = peer.user_id
 WHERE mine.user_id = ? ORDER BY c.id DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("list user conversations: %w", err)
	}
	defer rows.Close()
	values := make([]conversation.Summary, 0)
	for rows.Next() {
		var value conversation.Summary
		if err := rows.Scan(&value.ID, &value.Type, &value.MaxSequence, &value.LastReadSequence, &value.PeerID, &value.PeerName); err != nil {
			return nil, fmt.Errorf("scan user conversation: %w", err)
		}
		values = append(values, value)
	}
	return values, rows.Err()
}
