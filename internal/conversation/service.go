// Package conversation contains the authorization and synchronization rules for conversations.
package conversation

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"
)

const maxHistoryLimit = 100

var (
	ErrInvalidMember        = errors.New("invalid conversation member")
	ErrConversationNotFound = errors.New("conversation not found")
	ErrNotMember            = errors.New("not a conversation member")
	ErrNotGroupAdmin        = errors.New("group administrator required")
	ErrNotGroup             = errors.New("conversation is not a group")
	ErrInvalidReadSequence  = errors.New("invalid read sequence")
)

type Type string

const (
	TypeDirect Type = "DIRECT"
	TypeGroup  Type = "GROUP"
)

type Role string

const (
	RoleAdmin  Role = "ADMIN"
	RoleMember Role = "MEMBER"
)

type Conversation struct {
	ID          uint64
	Type        Type
	DirectKey   string
	MaxSequence uint64
	CreatedAt   time.Time
}

type MemberReadState struct {
	UserID           uint64
	LastReadSequence uint64
}

type ReadState struct {
	ConversationID uint64
	MaxSequence    uint64
	Members        []MemberReadState
}

type Message struct {
	ID             uint64
	ConversationID uint64
	Sequence       uint64
	SenderID       uint64
	Content        string
	CreatedAt      time.Time
}

// Repository is the persistence contract used by Service.
type Repository interface {
	FindOrCreateDirect(ctx context.Context, directKey string, userID, peerID uint64) (Conversation, error)
	CreateGroup(ctx context.Context, ownerID uint64, memberIDs []uint64) (Conversation, error)
	Conversation(ctx context.Context, conversationID uint64) (Conversation, error)
	MemberRole(ctx context.Context, conversationID, userID uint64) (Role, error)
	AddMember(ctx context.Context, conversationID, userID uint64, role Role) error
	ListMessages(ctx context.Context, conversationID, after uint64, limit int) ([]Message, error)
	UpdateLastReadSequence(ctx context.Context, conversationID, userID, sequence uint64) (uint64, error)
	ReadState(ctx context.Context, conversationID uint64) (ReadState, error)
}

type Service struct {
	repository Repository
}

func NewService(repository Repository) *Service {
	return &Service{repository: repository}
}

func (s *Service) CreateDirect(ctx context.Context, userID, peerID uint64) (Conversation, error) {
	if userID == 0 || peerID == 0 || userID == peerID {
		return Conversation{}, ErrInvalidMember
	}
	return s.repository.FindOrCreateDirect(ctx, directKey(userID, peerID), userID, peerID)
}

func (s *Service) CreateGroup(ctx context.Context, ownerID uint64, memberIDs []uint64) (Conversation, error) {
	if ownerID == 0 {
		return Conversation{}, ErrInvalidMember
	}
	members, err := groupMembers(ownerID, memberIDs)
	if err != nil {
		return Conversation{}, err
	}
	return s.repository.CreateGroup(ctx, ownerID, members)
}

func (s *Service) AddMember(ctx context.Context, actorID, conversationID, userID uint64) error {
	if actorID == 0 || conversationID == 0 || userID == 0 {
		return ErrInvalidMember
	}
	role, err := s.repository.MemberRole(ctx, conversationID, actorID)
	if err != nil {
		if errors.Is(err, ErrNotMember) || errors.Is(err, ErrConversationNotFound) {
			return ErrNotGroupAdmin
		}
		return err
	}
	if role != RoleAdmin {
		return ErrNotGroupAdmin
	}
	conversation, err := s.repository.Conversation(ctx, conversationID)
	if err != nil {
		if errors.Is(err, ErrConversationNotFound) {
			return ErrNotGroupAdmin
		}
		return err
	}
	if conversation.Type != TypeGroup {
		return ErrNotGroup
	}
	return s.repository.AddMember(ctx, conversationID, userID, RoleMember)
}

func (s *Service) ListMessages(ctx context.Context, userID, conversationID, after uint64, limit int) ([]Message, error) {
	if userID == 0 || conversationID == 0 {
		return nil, ErrNotMember
	}
	if _, err := s.repository.MemberRole(ctx, conversationID, userID); err != nil {
		if errors.Is(err, ErrNotMember) {
			return nil, ErrNotMember
		}
		return nil, err
	}
	limit = historyLimit(limit)
	messages, err := s.repository.ListMessages(ctx, conversationID, after, limit)
	if err != nil {
		return nil, err
	}
	sort.Slice(messages, func(i, j int) bool { return messages[i].Sequence < messages[j].Sequence })
	return messages, nil
}

func (s *Service) MarkRead(ctx context.Context, userID, conversationID, sequence uint64) (uint64, error) {
	if userID == 0 || conversationID == 0 {
		return 0, ErrNotMember
	}
	if sequence == 0 {
		return 0, ErrInvalidReadSequence
	}
	if _, err := s.repository.MemberRole(ctx, conversationID, userID); err != nil {
		if errors.Is(err, ErrNotMember) || errors.Is(err, ErrConversationNotFound) {
			return 0, ErrNotMember
		}
		return 0, err
	}
	value, err := s.repository.Conversation(ctx, conversationID)
	if err != nil {
		if errors.Is(err, ErrConversationNotFound) {
			return 0, ErrNotMember
		}
		return 0, err
	}
	if sequence > value.MaxSequence {
		return 0, ErrInvalidReadSequence
	}
	return s.repository.UpdateLastReadSequence(ctx, conversationID, userID, sequence)
}

func (s *Service) GetReadState(ctx context.Context, userID, conversationID uint64) (ReadState, error) {
	if userID == 0 || conversationID == 0 {
		return ReadState{}, ErrNotMember
	}
	if _, err := s.repository.MemberRole(ctx, conversationID, userID); err != nil {
		if errors.Is(err, ErrNotMember) || errors.Is(err, ErrConversationNotFound) {
			return ReadState{}, ErrNotMember
		}
		return ReadState{}, err
	}
	state, err := s.repository.ReadState(ctx, conversationID)
	if err != nil {
		return ReadState{}, err
	}
	sort.Slice(state.Members, func(i, j int) bool {
		return state.Members[i].UserID < state.Members[j].UserID
	})
	return state, nil
}

func directKey(userID, peerID uint64) string {
	if peerID < userID {
		userID, peerID = peerID, userID
	}
	return fmt.Sprintf("%d:%d", userID, peerID)
}

func historyLimit(limit int) int {
	if limit <= 0 || limit > maxHistoryLimit {
		return maxHistoryLimit
	}
	return limit
}

func groupMembers(ownerID uint64, memberIDs []uint64) ([]uint64, error) {
	members := make([]uint64, 0, len(memberIDs))
	seen := make(map[uint64]struct{}, len(memberIDs))
	for _, memberID := range memberIDs {
		if memberID == 0 {
			return nil, ErrInvalidMember
		}
		if memberID == ownerID {
			continue
		}
		if _, ok := seen[memberID]; ok {
			continue
		}
		seen[memberID] = struct{}{}
		members = append(members, memberID)
	}
	return members, nil
}
