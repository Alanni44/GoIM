package conversation

import (
	"context"
	"errors"
	"time"
)

const ConsentThreshold = 100
const MaxGroupMembers = 1000

var (
	ErrGroupFull             = errors.New("group member limit exceeded")
	ErrInvitationNotFound    = errors.New("invitation not found")
	ErrInvitationResolved    = errors.New("invitation already resolved")
	ErrAdmissionsUnavailable = errors.New("admission repository unavailable")
)

type Invitation struct {
	ID             uint64    `json:"id"`
	ConversationID uint64    `json:"conversation_id"`
	InviterID      uint64    `json:"inviter_id"`
	InviteeID      uint64    `json:"invitee_id"`
	Status         string    `json:"status"`
	CreatedAt      time.Time `json:"created_at"`
}

type Admission struct {
	Joined     bool        `json:"joined"`
	Invitation *Invitation `json:"invitation,omitempty"`
}

// AdmissionRepository makes authorization, counting and admission one atomic operation.
type AdmissionRepository interface {
	AdmitMember(context.Context, uint64, uint64, uint64) (Admission, error)
	ListInvitations(context.Context, uint64, uint64, int) ([]Invitation, error)
	RespondInvitation(context.Context, uint64, uint64, bool) (Invitation, error)
}

func RequiresConsent(memberCount int) (bool, error) {
	if memberCount >= MaxGroupMembers {
		return false, ErrGroupFull
	}
	return memberCount >= ConsentThreshold, nil
}

func (s *Service) ListInvitations(ctx context.Context, userID, after uint64, limit int) ([]Invitation, error) {
	if userID == 0 {
		return nil, ErrNotMember
	}
	r, ok := s.repository.(AdmissionRepository)
	if !ok {
		return nil, ErrAdmissionsUnavailable
	}
	return r.ListInvitations(ctx, userID, after, historyLimit(limit))
}

func (s *Service) RespondInvitation(ctx context.Context, userID, invitationID uint64, accept bool) (Invitation, error) {
	if userID == 0 || invitationID == 0 {
		return Invitation{}, ErrInvitationNotFound
	}
	r, ok := s.repository.(AdmissionRepository)
	if !ok {
		return Invitation{}, ErrAdmissionsUnavailable
	}
	return r.RespondInvitation(ctx, userID, invitationID, accept)
}
