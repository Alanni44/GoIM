package conversation

import (
	"context"
	"errors"

	"testing"
)

func TestAdmissionThresholdAndCapacity(t *testing.T) {
	for _, tc := range []struct {
		count int
		want  bool
	}{{0, false}, {99, false}, {100, true}, {999, true}} {
		got, err := RequiresConsent(tc.count)
		if err != nil || got != tc.want {
			t.Errorf("count=%d consent=%v err=%v", tc.count, got, err)
		}
	}
	if _, err := RequiresConsent(1000); !errors.Is(err, ErrGroupFull) {
		t.Fatalf("full group: %v", err)
	}
}

func TestNewMemberCannotReadBeforeJoining(t *testing.T) {
	r := newMemoryRepository()
	r.members[memberKey{7, 2}] = RoleMember
	r.messages[7] = []Message{{Sequence: 4}, {Sequence: 5}, {Sequence: 6}}
	service := NewService(&historyRepository{memoryRepository: r, boundary: 5})
	got, err := service.ListMessages(context.Background(), 2, 7, 0, 100)
	if err != nil || len(got) != 1 || got[0].Sequence != 6 {
		t.Fatalf("history=%+v err=%v; want only sequence 6", got, err)
	}
}

type historyRepository struct {
	*memoryRepository
	boundary uint64
}

func (r *historyRepository) MemberHistoryBoundary(context.Context, uint64, uint64) (uint64, error) {
	return r.boundary, nil
}

func TestGroupRejectsUnboundedMemberInput(t *testing.T) {
	members := make([]uint64, 1001)
	for i := range members {
		members[i] = uint64(i + 2)
	}
	r := newMemoryRepository()
	_, err := NewService(r).CreateGroup(context.Background(), 1, members)
	if err == nil || len(r.conversations) != 0 {
		t.Fatalf("oversized group accepted: %v", err)
	}
}
