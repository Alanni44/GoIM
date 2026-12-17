package mysql

import (
	"context"
	"database/sql"
	"errors"

	"goim/internal/conversation"
)

// All admission writers and message writers lock conversations first. The
// sequence captured here therefore separates messages before and after joining.
func lockGroup(ctx context.Context, tx *sql.Tx, id uint64) (uint64, error) {
	var kind conversation.Type
	var seq uint64
	err := tx.QueryRowContext(ctx, "SELECT type, max_sequence FROM conversations WHERE id=? FOR UPDATE", id).Scan(&kind, &seq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, conversation.ErrConversationNotFound
	}
	if err != nil {
		return 0, err
	}
	if kind != conversation.TypeGroup {
		return 0, conversation.ErrNotGroup
	}
	return seq, nil
}

func requireAdmin(ctx context.Context, tx *sql.Tx, group, actor uint64) error {
	var role conversation.Role
	err := tx.QueryRowContext(ctx, "SELECT role FROM conversation_members WHERE conversation_id=? AND user_id=?", group, actor).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return conversation.ErrNotGroupAdmin
	}
	if err != nil {
		return err
	}
	if role != conversation.RoleAdmin {
		return conversation.ErrNotGroupAdmin
	}
	return nil
}

func memberExists(ctx context.Context, tx *sql.Tx, group, user uint64) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM conversation_members WHERE conversation_id=? AND user_id=?", group, user).Scan(&n)
	return n > 0, err
}

func memberCount(ctx context.Context, tx *sql.Tx, group uint64) (int, error) {
	var n int
	err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM conversation_members WHERE conversation_id=?", group).Scan(&n)
	return n, err
}

func insertMember(ctx context.Context, tx *sql.Tx, group, user, seq uint64) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO conversation_members (conversation_id,user_id,role,history_after_sequence,last_read_sequence) VALUES (?,?,'MEMBER',?,?)", group, user, seq, seq)
	return err
}

func (r *ConversationMemberRepository) AdmitMember(ctx context.Context, actor, group, user uint64) (conversation.Admission, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return conversation.Admission{}, err
	}
	defer tx.Rollback()
	seq, err := lockGroup(ctx, tx, group)
	if err != nil {
		return conversation.Admission{}, err
	}
	if err := requireAdmin(ctx, tx, group, actor); err != nil {
		return conversation.Admission{}, err
	}
	exists, err := memberExists(ctx, tx, group, user)
	if err != nil {
		return conversation.Admission{}, err
	}
	if exists {
		return conversation.Admission{Joined: true}, tx.Commit()
	}
	n, err := memberCount(ctx, tx, group)
	if err != nil {
		return conversation.Admission{}, err
	}
	consent, err := conversation.RequiresConsent(n)
	if err != nil {
		return conversation.Admission{}, err
	}
	if !consent {
		if err := insertMember(ctx, tx, group, user, seq); err != nil {
			return conversation.Admission{}, err
		}
		return conversation.Admission{Joined: true}, tx.Commit()
	}
	var inv conversation.Invitation
	err = tx.QueryRowContext(ctx, "SELECT id,conversation_id,inviter_id,invitee_id,status,created_at FROM group_invitations WHERE conversation_id=? AND invitee_id=?", group, user).Scan(&inv.ID, &inv.ConversationID, &inv.InviterID, &inv.InviteeID, &inv.Status, &inv.CreatedAt)
	if err == nil && inv.Status == "PENDING" {
		return conversation.Admission{Invitation: &inv}, tx.Commit()
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return conversation.Admission{}, err
	}
	var pending int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM group_invitations WHERE conversation_id=? AND status='PENDING'", group).Scan(&pending); err != nil {
		return conversation.Admission{}, err
	}
	if n+pending >= conversation.MaxGroupMembers {
		return conversation.Admission{}, conversation.ErrGroupFull
	}
	if inv.ID != 0 {
		if _, err := tx.ExecContext(ctx, "DELETE FROM group_invitations WHERE id=?", inv.ID); err != nil {
			return conversation.Admission{}, err
		}
	}
	result, err := tx.ExecContext(ctx, "INSERT INTO group_invitations (conversation_id,inviter_id,invitee_id) VALUES (?,?,?)", group, actor, user)
	if err != nil {
		return conversation.Admission{}, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return conversation.Admission{}, err
	}
	err = tx.QueryRowContext(ctx, "SELECT id,conversation_id,inviter_id,invitee_id,status,created_at FROM group_invitations WHERE id=?", id).Scan(&inv.ID, &inv.ConversationID, &inv.InviterID, &inv.InviteeID, &inv.Status, &inv.CreatedAt)
	if err != nil {
		return conversation.Admission{}, err
	}
	return conversation.Admission{Invitation: &inv}, tx.Commit()
}

func (r *ConversationMemberRepository) ListInvitations(ctx context.Context, user, after uint64, limit int) ([]conversation.Invitation, error) {
	if limit < 1 || limit > 100 {
		limit = 100
	}
	rows, err := r.db.QueryContext(ctx, "SELECT id,conversation_id,inviter_id,invitee_id,status,created_at FROM group_invitations WHERE invitee_id=? AND status='PENDING' AND id>? ORDER BY id LIMIT ?", user, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]conversation.Invitation, 0)
	for rows.Next() {
		var inv conversation.Invitation
		if err := rows.Scan(&inv.ID, &inv.ConversationID, &inv.InviterID, &inv.InviteeID, &inv.Status, &inv.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, inv)
	}
	return result, rows.Err()
}

func (r *ConversationMemberRepository) RespondInvitation(ctx context.Context, user, id uint64, accept bool) (conversation.Invitation, error) {
	// Resolve the group without granting access, then lock in the same order as admission.
	var group uint64
	err := r.db.QueryRowContext(ctx, "SELECT conversation_id FROM group_invitations WHERE id=? AND invitee_id=?", id, user).Scan(&group)
	if errors.Is(err, sql.ErrNoRows) {
		return conversation.Invitation{}, conversation.ErrInvitationNotFound
	}
	if err != nil {
		return conversation.Invitation{}, err
	}
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return conversation.Invitation{}, err
	}
	defer tx.Rollback()
	seq, err := lockGroup(ctx, tx, group)
	if err != nil {
		return conversation.Invitation{}, err
	}
	var inv conversation.Invitation
	err = tx.QueryRowContext(ctx, "SELECT id,conversation_id,inviter_id,invitee_id,status,created_at FROM group_invitations WHERE id=? AND invitee_id=? FOR UPDATE", id, user).Scan(&inv.ID, &inv.ConversationID, &inv.InviterID, &inv.InviteeID, &inv.Status, &inv.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return conversation.Invitation{}, conversation.ErrInvitationNotFound
	}
	if err != nil {
		return conversation.Invitation{}, err
	}
	wanted := "DECLINED"
	if accept {
		wanted = "ACCEPTED"
	}
	if inv.Status == wanted {
		return inv, tx.Commit()
	}
	if inv.Status != "PENDING" {
		return conversation.Invitation{}, conversation.ErrInvitationResolved
	}
	if accept {
		if err := requireAdmin(ctx, tx, group, inv.InviterID); err != nil {
			return conversation.Invitation{}, err
		}
		exists, err := memberExists(ctx, tx, group, user)
		if err != nil {
			return conversation.Invitation{}, err
		}
		if !exists {
			n, err := memberCount(ctx, tx, group)
			if err != nil {
				return conversation.Invitation{}, err
			}
			if n >= conversation.MaxGroupMembers {
				return conversation.Invitation{}, conversation.ErrGroupFull
			}
			if err := insertMember(ctx, tx, group, user, seq); err != nil {
				return conversation.Invitation{}, err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE group_invitations SET status=? WHERE id=?", wanted, id); err != nil {
		return conversation.Invitation{}, err
	}
	inv.Status = wanted
	return inv, tx.Commit()
}

var _ conversation.AdmissionRepository = (*ConversationMemberRepository)(nil)
