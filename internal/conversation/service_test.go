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

func TestAddMemberDoesNotRevealWhetherGroupExists(t *testing.T) {
	repository := newMemoryRepository()
	repository.conversations[7] = Conversation{ID: 7, Type: TypeGroup}
	service := NewService(repository)

	for _, conversationID := range []uint64{7, 404} {
		err := service.AddMember(context.Background(), 99, conversationID, 2)
		if !errors.Is(err, ErrNotGroupAdmin) {
			t.Fatalf("AddMember() for conversation %d error = %v, want ErrNotGroupAdmin", conversationID, err)
		}
	}
}

func TestCreateGroupRejectsInvalidMembersBeforePersistence(t *testing.T) {
	repository := newMemoryRepository()
	service := NewService(repository)

	_, err := service.CreateGroup(context.Background(), 1, []uint64{2, 0})
	if !errors.Is(err, ErrInvalidMember) {
		t.Fatalf("CreateGroup() error = %v, want ErrInvalidMember", err)
	}
	if len(repository.conversations) != 0 {
		t.Fatalf("persisted conversations = %d, want 0", len(repository.conversations))
	}
}

func TestCreateGroupRepositoryFailureLeavesNoPartialGroup(t *testing.T) {
	repository := newMemoryRepository()
	repository.createGroupErr = errors.New("insert member failed")
	service := NewService(repository)

	_, err := service.CreateGroup(context.Background(), 1, []uint64{2, 3})
	if !errors.Is(err, repository.createGroupErr) {
		t.Fatalf("CreateGroup() error = %v, want repository error", err)
	}
	if len(repository.conversations) != 0 {
		t.Fatalf("persisted conversations = %d, want 0", len(repository.conversations))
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

func TestMarkReadAdvancesSequence(t *testing.T) {
	repository := newMemoryRepository()
	repository.conversations[7] = Conversation{ID: 7, Type: TypeDirect, MaxSequence: 12}
	repository.members[memberKey{conversationID: 7, userID: 1}] = RoleMember
	service := NewService(repository)

	got, err := service.MarkRead(context.Background(), 1, 7, 10)
	if err != nil {
		t.Fatalf("MarkRead() error = %v", err)
	}
	if got != 10 || repository.readSequences[memberKey{conversationID: 7, userID: 1}] != 10 {
		t.Fatalf("last read = %d, stored = %d; want 10", got, repository.readSequences[memberKey{conversationID: 7, userID: 1}])
	}
}

func TestMarkReadDoesNotRegressSequence(t *testing.T) {
	repository := newMemoryRepository()
	repository.conversations[7] = Conversation{ID: 7, Type: TypeDirect, MaxSequence: 12}
	repository.members[memberKey{conversationID: 7, userID: 1}] = RoleMember
	repository.readSequences[memberKey{conversationID: 7, userID: 1}] = 10
	service := NewService(repository)

	got, err := service.MarkRead(context.Background(), 1, 7, 4)
	if err != nil || got != 10 {
		t.Fatalf("MarkRead() = %d, %v; want 10, nil", got, err)
	}
}

func TestMarkReadRejectsFutureSequence(t *testing.T) {
	repository := newMemoryRepository()
	repository.conversations[7] = Conversation{ID: 7, Type: TypeDirect, MaxSequence: 12}
	repository.members[memberKey{conversationID: 7, userID: 1}] = RoleMember
	service := NewService(repository)

	_, err := service.MarkRead(context.Background(), 1, 7, 13)
	if !errors.Is(err, ErrInvalidReadSequence) {
		t.Fatalf("MarkRead() error = %v, want ErrInvalidReadSequence", err)
	}
	if repository.updateReadCalls != 0 {
		t.Fatalf("UpdateLastReadSequence calls = %d, want 0", repository.updateReadCalls)
	}
}

func TestMarkReadRejectsNonMember(t *testing.T) {
	repository := newMemoryRepository()
	repository.conversations[7] = Conversation{ID: 7, Type: TypeDirect, MaxSequence: 12}
	service := NewService(repository)

	_, err := service.MarkRead(context.Background(), 99, 7, 10)
	if !errors.Is(err, ErrNotMember) {
		t.Fatalf("MarkRead() error = %v, want ErrNotMember", err)
	}
}

func TestGetReadStateRejectsNonMember(t *testing.T) {
	repository := newMemoryRepository()
	repository.conversations[7] = Conversation{ID: 7, Type: TypeDirect, MaxSequence: 12}
	service := NewService(repository)

	_, err := service.GetReadState(context.Background(), 99, 7)
	if !errors.Is(err, ErrNotMember) {
		t.Fatalf("GetReadState() error = %v, want ErrNotMember", err)
	}
}

func TestGetReadStateReturnsMembersOrderedByUserID(t *testing.T) {
	repository := newMemoryRepository()
	repository.conversations[7] = Conversation{ID: 7, Type: TypeGroup, MaxSequence: 12}
	repository.members[memberKey{conversationID: 7, userID: 2}] = RoleMember
	repository.members[memberKey{conversationID: 7, userID: 1}] = RoleAdmin
	repository.readSequences[memberKey{conversationID: 7, userID: 1}] = 12
	repository.readSequences[memberKey{conversationID: 7, userID: 2}] = 10
	service := NewService(repository)

	state, err := service.GetReadState(context.Background(), 1, 7)
	if err != nil {
		t.Fatalf("GetReadState() error = %v", err)
	}
	if state.ConversationID != 7 || state.MaxSequence != 12 {
		t.Fatalf("state = %#v, want conversation 7 max 12", state)
	}
	if len(state.Members) != 2 || state.Members[0].UserID != 1 || state.Members[1].UserID != 2 {
		t.Fatalf("members = %#v, want user IDs [1 2]", state.Members)
	}
}

type memberKey struct {
	conversationID uint64
	userID         uint64
}

type memoryRepository struct {
	conversations   map[uint64]Conversation
	direct          map[string]Conversation
	members         map[memberKey]Role
	messages        map[uint64][]Message
	readSequences   map[memberKey]uint64
	directKey       string
	limit           int
	listCalls       int
	updateReadCalls int
	createGroupErr  error
}

func newMemoryRepository() *memoryRepository {
	return &memoryRepository{
		conversations: make(map[uint64]Conversation),
		direct:        make(map[string]Conversation),
		members:       make(map[memberKey]Role),
		messages:      make(map[uint64][]Message),
		readSequences: make(map[memberKey]uint64),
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

func (r *memoryRepository) CreateGroup(_ context.Context, ownerID uint64, memberIDs []uint64) (Conversation, error) {
	if r.createGroupErr != nil {
		return Conversation{}, r.createGroupErr
	}
	conversation := Conversation{ID: uint64(len(r.conversations) + 1), Type: TypeGroup}
	r.conversations[conversation.ID] = conversation
	r.members[memberKey{conversation.ID, ownerID}] = RoleAdmin
	for _, memberID := range memberIDs {
		if memberID != ownerID {
			r.members[memberKey{conversation.ID, memberID}] = RoleMember
		}
	}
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

func (r *memoryRepository) UpdateLastReadSequence(_ context.Context, conversationID, userID, sequence uint64) (uint64, error) {
	r.updateReadCalls++
	key := memberKey{conversationID: conversationID, userID: userID}
	if sequence > r.readSequences[key] {
		r.readSequences[key] = sequence
	}
	return r.readSequences[key], nil
}

func (r *memoryRepository) ReadState(_ context.Context, conversationID uint64) (ReadState, error) {
	value, ok := r.conversations[conversationID]
	if !ok {
		return ReadState{}, ErrConversationNotFound
	}
	state := ReadState{ConversationID: conversationID, MaxSequence: value.MaxSequence}
	for key := range r.members {
		if key.conversationID == conversationID {
			state.Members = append(state.Members, MemberReadState{
				UserID: key.userID, LastReadSequence: r.readSequences[key],
			})
		}
	}
	return state, nil
}

var _ Repository = (*memoryRepository)(nil)

func (r *memoryRepository) MemberHistoryBoundary(context.Context, uint64, uint64) (uint64, error) {
	return 0, nil
}

func (r *memoryRepository) ListUserConversations(context.Context, uint64) ([]Summary, error) {
	return nil, nil
}
