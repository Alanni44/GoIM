package conversation

import (
	"context"
	"errors"
	"testing"
)

func TestCreateDirectUsesCanonicalKeyAndReturnsExistingConversation(t *testing.T) {
	repository := newMemoryRepository()
	service := NewService(repository)

	first, err := service.CreateDirect(context.Background(), 9, 3)
	if err != nil {
		t.Fatalf("CreateDirect() first error = %v", err)
	}
	second, err := service.CreateDirect(context.Background(), 3, 9)
	if err != nil {
		t.Fatalf("CreateDirect() second error = %v", err)
	}
	if first.ID != second.ID {
		t.Fatalf("conversation IDs = %d, %d; want one conversation", first.ID, second.ID)
	}
	if repository.directKey != "3:9" {
		t.Fatalf("direct key = %q, want %q", repository.directKey, "3:9")
	}
}

func TestAddMemberRequiresGroupAdmin(t *testing.T) {
	repository := newMemoryRepository()
	repository.conversations[7] = Conversation{ID: 7, Type: TypeGroup}
	repository.members[memberKey{conversationID: 7, userID: 1}] = RoleMember
	service := NewService(repository)

	err := service.AddMember(context.Background(), 1, 7, 2)
	if !errors.Is(err, ErrNotGroupAdmin) {
		t.Fatalf("AddMember() error = %v, want ErrNotGroupAdmin", err)
	}
}

func TestListMessagesRejectsNonMember(t *testing.T) {
	repository := newMemoryRepository()
	repository.conversations[7] = Conversation{ID: 7, Type: TypeGroup}
	service := NewService(repository)

	_, err := service.ListMessages(context.Background(), 99, 7, 0, 100)
	if !errors.Is(err, ErrNotMember) {
		t.Fatalf("ListMessages() error = %v, want ErrNotMember", err)
	}
	if repository.listCalls != 0 {
		t.Fatalf("ListMessages called repository %d times; want no query for non-member", repository.listCalls)
	}
}

func TestListMessagesReturnsAscendingSequenceAndClampsLimit(t *testing.T) {
	repository := newMemoryRepository()
	repository.members[memberKey{conversationID: 7, userID: 1}] = RoleMember
	repository.messages[7] = []Message{
		{ID: 3, ConversationID: 7, Sequence: 3, SenderID: 1, Content: "third"},
		{ID: 1, ConversationID: 7, Sequence: 1, SenderID: 1, Content: "first"},
		{ID: 2, ConversationID: 7, Sequence: 2, SenderID: 1, Content: "second"},
	}
	service := NewService(repository)

	messages, err := service.ListMessages(context.Background(), 1, 7, 1, 999)
	if err != nil {
		t.Fatalf("ListMessages() error = %v", err)
	}
	if len(messages) != 2 || messages[0].Sequence != 2 || messages[1].Sequence != 3 {
		t.Fatalf("sequences = %#v, want [2 3]", messages)
	}
	if repository.limit != maxHistoryLimit {
		t.Fatalf("repository limit = %d, want %d", repository.limit, maxHistoryLimit)
	}
}

type memberKey struct {
	conversationID uint64
	userID         uint64
}

type memoryRepository struct {
	conversations map[uint64]Conversation
	direct        map[string]Conversation
	members       map[memberKey]Role
	messages      map[uint64][]Message
	directKey     string
	limit         int
	listCalls     int
}

func newMemoryRepository() *memoryRepository {
	return &memoryRepository{
		conversations: make(map[uint64]Conversation),
		direct:        make(map[string]Conversation),
		members:       make(map[memberKey]Role),
		messages:      make(map[uint64][]Message),
	}
}

func (r *memoryRepository) FindOrCreateDirect(_ context.Context, key string, userID, peerID uint64) (Conversation, error) {
	r.directKey = key
	if conversation, ok := r.direct[key]; ok {
		return conversation, nil
	}
	conversation := Conversation{ID: uint64(len(r.direct) + 1), Type: TypeDirect, DirectKey: key}
	r.direct[key] = conversation
	r.members[memberKey{conversation.ID, userID}] = RoleMember
	r.members[memberKey{conversation.ID, peerID}] = RoleMember
	return conversation, nil
}

func (r *memoryRepository) CreateGroup(_ context.Context, ownerID uint64) (Conversation, error) {
	conversation := Conversation{ID: uint64(len(r.conversations) + 1), Type: TypeGroup}
	r.conversations[conversation.ID] = conversation
	r.members[memberKey{conversation.ID, ownerID}] = RoleAdmin
	return conversation, nil
}

func (r *memoryRepository) Conversation(_ context.Context, conversationID uint64) (Conversation, error) {
	conversation, ok := r.conversations[conversationID]
	if !ok {
		return Conversation{}, ErrConversationNotFound
	}
	return conversation, nil
}

func (r *memoryRepository) MemberRole(_ context.Context, conversationID, userID uint64) (Role, error) {
	role, ok := r.members[memberKey{conversationID, userID}]
	if !ok {
		return "", ErrNotMember
	}
	return role, nil
}

func (r *memoryRepository) AddMember(_ context.Context, conversationID, userID uint64, role Role) error {
	r.members[memberKey{conversationID, userID}] = role
	return nil
}

func (r *memoryRepository) ListMessages(_ context.Context, conversationID, after uint64, limit int) ([]Message, error) {
	r.listCalls++
	r.limit = limit
	var result []Message
	for _, message := range r.messages[conversationID] {
		if message.Sequence > after {
			result = append(result, message)
		}
	}
	return result, nil
}

var _ Repository = (*memoryRepository)(nil)
