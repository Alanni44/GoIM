# 会话已读状态实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (- [ ]) syntax for tracking.

**目标：** 实现会话成员上报已读 Sequence、查询全体成员已读游标，以及由客户端据此判断单聊或群聊消息是否已读的 HTTP 能力。

**架构：** conversation.Service 负责成员鉴权、Sequence 合法性和结果排序；MySQL 仓储以 conversation_members.last_read_sequence 为唯一事实来源，并通过 GREATEST 保证游标单调递增。HTTP 层只负责请求解析、稳定错误映射和公开 JSON 结构。

**技术栈：** Go、Gin、database/sql、MySQL、Go 标准 testing。

## 全局约束

- 客户端上报实际看到的最后一条消息 Sequence，服务端不得自动使用最新 Sequence。
- Sequence 必须大于零，且不得超过会话当前 max_sequence。
- 每个 (conversation_id, user_id) 的游标只能前进，重复或较小上报必须幂等。
- 非成员不能写入或查询已读状态，HTTP 统一返回 403 forbidden。
- 不增加 WebSocket READ 帧，不写 message_receipts，不提供精确已读时间。
- 现有表已包含 last_read_sequence，不新增数据库迁移。
- 每段生产代码必须先有能够正确失败的自动化测试。

## 文件职责

- 修改 internal/conversation/service.go：已读领域类型、错误、仓储契约和服务方法。
- 修改 internal/conversation/service_test.go：鉴权、上限、单调性和排序测试。
- 修改 internal/repository/mysql/conversation_member.go：读取 max_sequence、更新游标、查询状态。
- 创建 internal/repository/mysql/read_state_test.go：真实 MySQL 集成测试。
- 修改 internal/gateway/handler_test.go：补齐现有测试仓储的扩展接口。
- 修改 internal/transport/httpapi/conversation_handler_test.go：补齐测试仓储并测试新接口。
- 修改 internal/transport/httpapi/conversation_handler.go：两个 HTTP 处理器。
- 修改 internal/transport/httpapi/router.go：注册受保护路由。
- 修改 docs/protocol.md：公开客户端协议。

---

### Task 1: 领域服务与 MySQL 已读游标

**文件：**
- 修改：internal/conversation/service.go
- 修改：internal/conversation/service_test.go
- 修改：internal/repository/mysql/conversation_member.go
- 创建：internal/repository/mysql/read_state_test.go
- 修改：internal/gateway/handler_test.go
- 修改：internal/transport/httpapi/conversation_handler_test.go

**接口：**
- 产出：Service.MarkRead(ctx context.Context, userID, conversationID, sequence uint64) (uint64, error)
- 产出：Service.GetReadState(ctx context.Context, userID, conversationID uint64) (ReadState, error)
- 产出：Repository.UpdateLastReadSequence(ctx context.Context, conversationID, userID, sequence uint64) (uint64, error)
- 产出：Repository.ReadState(ctx context.Context, conversationID uint64) (ReadState, error)
- 产出：ReadState、MemberReadState、ErrInvalidReadSequence

- [ ] **步骤 1：写领域服务失败测试**

在 internal/conversation/service_test.go 增加：

~~~go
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
~~~

给 memoryRepository 增加：

~~~go
readSequences  map[memberKey]uint64
updateReadCalls int
~~~

在 newMemoryRepository 初始化 readSequences，并增加：

~~~go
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
~~~

- [ ] **步骤 2：运行测试并确认 RED**

运行：

~~~powershell
go test ./internal/conversation -run 'TestMarkRead|TestGetReadState' -count=1
~~~

预期：编译失败，报告 Conversation.MaxSequence、Service.MarkRead、Service.GetReadState、ReadState 或 MemberReadState 尚未定义。失败不得来自测试语法错误。

- [ ] **步骤 3：写 MySQL 集成失败测试**

创建 internal/repository/mysql/read_state_test.go：

~~~go
package mysql

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"goim/internal/conversation"
)

func TestReadStatePersistsMonotonicMemberCursor(t *testing.T) {
	db := openTestDatabase(t)
	resetSchema(t, db)
	seedReadStateConversation(t, db)
	service := conversation.NewService(NewConversationMemberRepository(db))

	got, err := service.MarkRead(context.Background(), 1, 7, 10)
	if err != nil || got != 10 {
		t.Fatalf("MarkRead(10) = %d, %v; want 10, nil", got, err)
	}
	got, err = service.MarkRead(context.Background(), 1, 7, 4)
	if err != nil || got != 10 {
		t.Fatalf("MarkRead(4) = %d, %v; want 10, nil", got, err)
	}
	state, err := service.GetReadState(context.Background(), 1, 7)
	if err != nil {
		t.Fatalf("GetReadState() error = %v", err)
	}
	if state.MaxSequence != 12 || len(state.Members) != 2 ||
		state.Members[0].UserID != 1 || state.Members[0].LastReadSequence != 10 ||
		state.Members[1].UserID != 2 {
		t.Fatalf("state = %#v, want ordered members and user 1 at sequence 10", state)
	}
}

func TestReadStateRejectsFutureSequence(t *testing.T) {
	db := openTestDatabase(t)
	resetSchema(t, db)
	seedReadStateConversation(t, db)
	service := conversation.NewService(NewConversationMemberRepository(db))

	_, err := service.MarkRead(context.Background(), 1, 7, 13)
	if !errors.Is(err, conversation.ErrInvalidReadSequence) {
		t.Fatalf("MarkRead() error = %v, want ErrInvalidReadSequence", err)
	}
}

func seedReadStateConversation(t *testing.T, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}) {
	t.Helper()
	ctx := context.Background()
	statements := []struct {
		query string
		args  []any
	}{
		{"INSERT INTO users (id, username, password_hash, display_name) VALUES (?, ?, ?, ?)", []any{1, "reader-1", "hash", "Reader 1"}},
		{"INSERT INTO users (id, username, password_hash, display_name) VALUES (?, ?, ?, ?)", []any{2, "reader-2", "hash", "Reader 2"}},
		{"INSERT INTO conversations (id, type, max_sequence) VALUES (?, ?, ?)", []any{7, conversation.TypeDirect, 12}},
		{"INSERT INTO conversation_members (conversation_id, user_id, role) VALUES (?, ?, ?)", []any{7, 1, conversation.RoleMember}},
		{"INSERT INTO conversation_members (conversation_id, user_id, role) VALUES (?, ?, ?)", []any{7, 2, conversation.RoleMember}},
	}
	for _, statement := range statements {
		if _, err := db.ExecContext(ctx, statement.query, statement.args...); err != nil {
			t.Fatalf("seed read state fixture: %v", err)
		}
	}
}
~~~

运行：

~~~powershell
go test ./internal/repository/mysql -run 'TestReadState' -count=1
~~~

预期：实现前因已读领域 API 缺失而编译失败。未设置 GOIM_TEST_MYSQL_DSN 时，完成实现后的绿色阶段会按项目约定跳过真实数据库连接。

- [ ] **步骤 4：实现领域类型、服务规则和仓储契约**

在 internal/conversation/service.go 增加：

~~~go
var ErrInvalidReadSequence = errors.New("invalid read sequence")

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
~~~

给 Repository 增加：

~~~go
UpdateLastReadSequence(ctx context.Context, conversationID, userID, sequence uint64) (uint64, error)
ReadState(ctx context.Context, conversationID uint64) (ReadState, error)
~~~

在 Service 上增加：

~~~go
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
~~~

- [ ] **步骤 5：实现 MySQL 仓储**

把 Conversation 查询改为读取 max_sequence：

~~~go
err := r.db.QueryRowContext(ctx,
	"SELECT id, type, COALESCE(direct_key, ''), max_sequence, created_at FROM conversations WHERE id = ?",
	conversationID,
).Scan(&value.ID, &value.Type, &value.DirectKey, &value.MaxSequence, &value.CreatedAt)
~~~

增加：

~~~go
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
~~~

- [ ] **步骤 6：补齐已有测试仓储接口**

给 internal/gateway/handler_test.go 的 syncConversationRepository 增加：

~~~go
func (*syncConversationRepository) UpdateLastReadSequence(context.Context, uint64, uint64, uint64) (uint64, error) {
	return 0, errors.New("not implemented")
}

func (*syncConversationRepository) ReadState(context.Context, uint64) (conversation.ReadState, error) {
	return conversation.ReadState{}, errors.New("not implemented")
}
~~~

给 httpConversationStore 增加 maxSequence、lastReadSequence、updateReadCalls、readState、updateReadErr、readStateErr 字段；让 Conversation 返回 MaxSequence: s.maxSequence；再增加：

~~~go
func (s *httpConversationStore) UpdateLastReadSequence(_ context.Context, _, _ uint64, sequence uint64) (uint64, error) {
	s.updateReadCalls++
	if s.updateReadErr != nil {
		return 0, s.updateReadErr
	}
	if sequence > s.lastReadSequence {
		s.lastReadSequence = sequence
	}
	return s.lastReadSequence, nil
}

func (s *httpConversationStore) ReadState(context.Context, uint64) (conversation.ReadState, error) {
	if s.readStateErr != nil {
		return conversation.ReadState{}, s.readStateErr
	}
	return s.readState, nil
}
~~~

- [ ] **步骤 7：格式化并确认 GREEN**

运行：

~~~powershell
gofmt -w internal/conversation/service.go internal/conversation/service_test.go internal/repository/mysql/conversation_member.go internal/repository/mysql/read_state_test.go internal/gateway/handler_test.go internal/transport/httpapi/conversation_handler_test.go
go test ./internal/conversation ./internal/repository/mysql ./internal/gateway ./internal/transport/httpapi -count=1
~~~

预期：全部包返回 ok；未配置 MySQL DSN 时仅数据库集成用例跳过。

- [ ] **步骤 8：提交**

~~~powershell
git add internal/conversation/service.go internal/conversation/service_test.go internal/repository/mysql/conversation_member.go internal/repository/mysql/read_state_test.go internal/gateway/handler_test.go internal/transport/httpapi/conversation_handler_test.go
git commit -m "feat: add conversation read state domain"
~~~

---

### Task 2: HTTP 已读接口

**文件：**
- 修改：internal/transport/httpapi/conversation_handler_test.go
- 修改：internal/transport/httpapi/conversation_handler.go
- 修改：internal/transport/httpapi/router.go

**接口：**
- 消费：Service.MarkRead 和 Service.GetReadState
- 产出：PUT /v1/conversations/:id/read
- 产出：GET /v1/conversations/:id/read-state

- [ ] **步骤 1：写 HTTP 失败测试**

增加三个核心测试：

~~~go
func TestMarkConversationReadReturnsStoredSequence(t *testing.T) {
	store := &httpConversationStore{member: true, maxSequence: 12}
	router, token := newConversationRouter(t, store)
	req := httptest.NewRequest(http.MethodPut, "/v1/conversations/7/read", bytes.NewBufferString(`{"sequence":10}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()

	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rr.Code, rr.Body.String())
	}
	if got, want := rr.Body.String(), "{\"conversation_id\":7,\"last_read_sequence\":10}\n"; got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
}

func TestMarkConversationReadRejectsFutureSequence(t *testing.T) {
	store := &httpConversationStore{member: true, maxSequence: 12}
	router, token := newConversationRouter(t, store)
	req := httptest.NewRequest(http.MethodPut, "/v1/conversations/7/read", bytes.NewBufferString(`{"sequence":13}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()

	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusBadRequest || store.updateReadCalls != 0 {
		t.Fatalf("status = %d, update calls = %d; want 400, 0", rr.Code, store.updateReadCalls)
	}
}

func TestConversationReadStateReturnsOrderedMemberCursors(t *testing.T) {
	store := &httpConversationStore{
		member: true,
		readState: conversation.ReadState{
			ConversationID: 7,
			MaxSequence: 12,
			Members: []conversation.MemberReadState{
				{UserID: 2, LastReadSequence: 10},
				{UserID: 1, LastReadSequence: 12},
			},
		},
	}
	router, token := newConversationRouter(t, store)
	req := httptest.NewRequest(http.MethodGet, "/v1/conversations/7/read-state", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()

	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rr.Code, rr.Body.String())
	}
	var response struct {
		ConversationID uint64 `json:"conversation_id"`
		MaxSequence uint64 `json:"max_sequence"`
		Members []struct {
			UserID uint64 `json:"user_id"`
			LastReadSequence uint64 `json:"last_read_sequence"`
		} `json:"members"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.ConversationID != 7 || response.MaxSequence != 12 ||
		len(response.Members) != 2 || response.Members[0].UserID != 1 || response.Members[1].UserID != 2 {
		t.Fatalf("response = %#v, want ordered members [1 2]", response)
	}
}
~~~

再添加以下错误映射测试：

~~~go
func TestConversationReadEndpointsRejectNonMember(t *testing.T) {
	tests := []struct {
		method string
		path   string
		body   string
	}{
		{method: http.MethodPut, path: "/v1/conversations/7/read", body: `{"sequence":1}`},
		{method: http.MethodGet, path: "/v1/conversations/7/read-state"},
	}
	for _, testCase := range tests {
		t.Run(testCase.method+testCase.path, func(t *testing.T) {
			store := &httpConversationStore{member: false, maxSequence: 1}
			router, token := newConversationRouter(t, store)
			req := httptest.NewRequest(testCase.method, testCase.path, bytes.NewBufferString(testCase.body))
			req.Header.Set("Authorization", "Bearer "+token)
			rr := httptest.NewRecorder()

			router.ServeHTTP(rr, req)

			if rr.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403; body=%s", rr.Code, rr.Body.String())
			}
		})
	}
}

func TestMarkConversationReadRejectsInvalidBody(t *testing.T) {
	for _, body := range []string{`{"sequence":0}`, `{"sequence":`} {
		store := &httpConversationStore{member: true, maxSequence: 12}
		router, token := newConversationRouter(t, store)
		req := httptest.NewRequest(http.MethodPut, "/v1/conversations/7/read", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rr := httptest.NewRecorder()

		router.ServeHTTP(rr, req)

		if rr.Code != http.StatusBadRequest {
			t.Fatalf("body %q: status = %d, want 400; response=%s", body, rr.Code, rr.Body.String())
		}
		if got, want := rr.Body.String(), "{\"code\":\"invalid_request\",\"message\":\"invalid request\"}\n"; got != want {
			t.Fatalf("body = %q, want %q", got, want)
		}
	}
}

func TestConversationReadEndpointsMapRepositoryFailure(t *testing.T) {
	tests := []struct {
		method string
		path   string
		body   string
		store  *httpConversationStore
	}{
		{
			method: http.MethodPut,
			path:   "/v1/conversations/7/read",
			body:   `{"sequence":1}`,
			store:  &httpConversationStore{member: true, maxSequence: 1, updateReadErr: errors.New("database unavailable")},
		},
		{
			method: http.MethodGet,
			path:   "/v1/conversations/7/read-state",
			store:  &httpConversationStore{member: true, readStateErr: errors.New("database unavailable")},
		},
	}
	for _, testCase := range tests {
		t.Run(testCase.method+testCase.path, func(t *testing.T) {
			router, token := newConversationRouter(t, testCase.store)
			req := httptest.NewRequest(testCase.method, testCase.path, bytes.NewBufferString(testCase.body))
			req.Header.Set("Authorization", "Bearer "+token)
			rr := httptest.NewRecorder()

			router.ServeHTTP(rr, req)

			if rr.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500; body=%s", rr.Code, rr.Body.String())
			}
			if got, want := rr.Body.String(), "{\"code\":\"internal_error\",\"message\":\"internal server error\"}\n"; got != want {
				t.Fatalf("body = %q, want %q", got, want)
			}
		})
	}
}
~~~

- [ ] **步骤 2：运行测试并确认 RED**

运行：

~~~powershell
go test ./internal/transport/httpapi -run 'TestMarkConversationRead|TestConversationReadState|TestConversationReadEndpoints' -count=1
~~~

预期：成功路径得到 404，证明新路由尚未实现；其他失败不得来自测试编译错误。

- [ ] **步骤 3：实现处理器**

在 conversation_handler.go 增加：

~~~go
type markReadRequest struct {
	Sequence uint64 `json:"sequence"`
}

func (h *conversationHandler) markRead(c *gin.Context) {
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		writeError(c, http.StatusUnauthorized, "unauthenticated", "authentication required")
		return
	}
	conversationID, ok := pathUint64(c, "id")
	if !ok {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	var request markReadRequest
	if json.NewDecoder(c.Request.Body).Decode(&request) != nil {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	sequence, err := h.service.MarkRead(c.Request.Context(), userID, conversationID, request.Sequence)
	if errors.Is(err, conversation.ErrInvalidReadSequence) {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	if errors.Is(err, conversation.ErrNotMember) {
		writeError(c, http.StatusForbidden, "forbidden", "conversation membership required")
		return
	}
	if err != nil {
		writeError(c, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	writeJSON(c, http.StatusOK, struct {
		ConversationID uint64 `json:"conversation_id"`
		LastReadSequence uint64 `json:"last_read_sequence"`
	}{ConversationID: conversationID, LastReadSequence: sequence})
}

type publicMemberReadState struct {
	UserID uint64 `json:"user_id"`
	LastReadSequence uint64 `json:"last_read_sequence"`
}

func (h *conversationHandler) getReadState(c *gin.Context) {
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		writeError(c, http.StatusUnauthorized, "unauthenticated", "authentication required")
		return
	}
	conversationID, ok := pathUint64(c, "id")
	if !ok {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	state, err := h.service.GetReadState(c.Request.Context(), userID, conversationID)
	if errors.Is(err, conversation.ErrNotMember) {
		writeError(c, http.StatusForbidden, "forbidden", "conversation membership required")
		return
	}
	if err != nil {
		writeError(c, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	members := make([]publicMemberReadState, 0, len(state.Members))
	for _, member := range state.Members {
		members = append(members, publicMemberReadState{
			UserID: member.UserID, LastReadSequence: member.LastReadSequence,
		})
	}
	writeJSON(c, http.StatusOK, struct {
		ConversationID uint64 `json:"conversation_id"`
		MaxSequence uint64 `json:"max_sequence"`
		Members []publicMemberReadState `json:"members"`
	}{ConversationID: state.ConversationID, MaxSequence: state.MaxSequence, Members: members})
}
~~~

- [ ] **步骤 4：注册路由**

在 router.go 增加：

~~~go
v1.PUT("/conversations/:id/read", RequireUser(tokens), conversationHandler.markRead)
v1.GET("/conversations/:id/read-state", RequireUser(tokens), conversationHandler.getReadState)
~~~

- [ ] **步骤 5：格式化并确认 GREEN**

运行：

~~~powershell
gofmt -w internal/transport/httpapi/conversation_handler.go internal/transport/httpapi/conversation_handler_test.go internal/transport/httpapi/router.go
go test ./internal/transport/httpapi ./internal/conversation ./internal/gateway -count=1
~~~

预期：全部返回 ok，现有会话、群组、历史同步和 Gin 路由兼容测试保持通过。

- [ ] **步骤 6：提交**

~~~powershell
git add internal/transport/httpapi/conversation_handler.go internal/transport/httpapi/conversation_handler_test.go internal/transport/httpapi/router.go
git commit -m "feat: expose conversation read state APIs"
~~~

---

### Task 3: 协议文档与全量验证

**文件：**
- 修改：docs/protocol.md

**接口：**
- 消费：任务 2 的两个 HTTP 路由和 JSON 结构。
- 产出：公开客户端接入说明与最终验证证据。

- [ ] **步骤 1：更新 HTTP 路由表**

加入：

~~~markdown
| PUT /v1/conversations/{id}/read | id path; JSON sequence for the last message actually shown to the user | 200 {conversation_id,last_read_sequence} |
| GET /v1/conversations/{id}/read-state | id path | 200 {conversation_id,max_sequence,members:[{user_id,last_read_sequence}]} |
~~~

- [ ] **步骤 2：记录已读语义**

在 HTTP 路由表后加入：

~~~markdown
Read state is a per-member, monotonically increasing conversation cursor. A
message is read by a member when last_read_sequence >= message.sequence.
Clients must report the last sequence actually displayed to the user; they must
not blindly copy the latest server sequence because a concurrent message may not
have been seen. A zero or future sequence returns 400, and non-members receive
403. Read state does not currently include a WebSocket READ frame, per-message
receipt rows, or exact read timestamps.
~~~

- [ ] **步骤 3：执行最终验证**

运行：

~~~powershell
gofmt -w internal/conversation/service.go internal/conversation/service_test.go internal/repository/mysql/conversation_member.go internal/repository/mysql/read_state_test.go internal/gateway/handler_test.go internal/transport/httpapi/conversation_handler.go internal/transport/httpapi/conversation_handler_test.go internal/transport/httpapi/router.go
go test ./... -count=1
go vet ./...
git diff --check
~~~

预期：go test 和 go vet 退出码均为 0，git diff --check 无输出。未设置 GOIM_TEST_MYSQL_DSN 时 MySQL 集成测试按既有规则跳过；设置后新增数据库断言必须全部通过。

- [ ] **步骤 4：逐项核对规格**

~~~text
[x] PUT 接口接收客户端实际可见 Sequence
[x] GET 接口返回 max_sequence 和按 user_id 排序的成员游标
[x] 游标单调递增且重复请求幂等
[x] 零值和未来 Sequence 返回 400
[x] 非成员写入和查询返回 403
[x] 仓储异常返回 500 且不泄漏内部错误
[x] 没有新增迁移、WebSocket READ 帧或 message_receipts 写入
~~~

- [ ] **步骤 5：提交文档**

~~~powershell
git add docs/protocol.md
git commit -m "docs: document conversation read state"
~~~
