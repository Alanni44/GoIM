package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/segmentio/kafka-go"
	imv1 "goim/api/proto/im/v1"
	"testing"
	"time"
)

type commitRetryReader struct {
	fakeReader
	failures int
}

func TestSoloGroupMessageNeedsNoPushOrDeadLetter(t *testing.T) {
	for _, recipients := range []string{"null", "[]"} {
		r := &fakeReader{record: ConsumerRecord{Value: []byte(`{"message_id":1,"conversation_id":1,"sequence":1,"sender_id":1,"content":"note to self","recipient_ids":` + recipients + `}`)}}
		sink := &fakeDeadLetters{}
		d := &fakeDialer{}
		c := NewConsumer(r, NewService(&fakeRoutes{}, d, time.Second), sink)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		r.cancel = cancel
		_ = c.Run(ctx)
		cancel()
		if r.commits != 1 || sink.calls != 0 || len(d.calls) != 0 {
			t.Fatalf("solo group: commits=%d dead letters=%d deliveries=%d", r.commits, sink.calls, len(d.calls))
		}
	}
}

func (r *commitRetryReader) Commit(ctx context.Context, rec ConsumerRecord) error {
	if r.failures > 0 {
		r.failures--
		return errors.New("commit unavailable")
	}
	return r.fakeReader.Commit(ctx, rec)
}
func TestCommitRetryDoesNotRepeatDelivery(t *testing.T) {
	r := &commitRetryReader{fakeReader: fakeReader{record: ConsumerRecord{Value: []byte(`{"message_id":1,"conversation_id":1,"sequence":1,"sender_id":1,"content":"x","recipient_ids":[3]}`)}}, failures: 1}
	d := &fakeDialer{}
	c := NewConsumer(r, NewService(&fakeRoutes{routes: map[string]string{"3": "gateway"}}, d, time.Second))
	c.retryDelay = time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	r.cancel = cancel
	_ = c.Run(ctx)
	if len(d.calls) != 1 {
		t.Fatalf("delivery attempts = %d, want 1", len(d.calls))
	}
}
func TestServiceContinuesAfterFailedRecipient(t *testing.T) {
	d := &fakeDialer{failuresRemaining: 1}
	s := NewService(&fakeRoutes{routes: map[string]string{"2": "a", "3": "b"}}, d, time.Second)
	err := s.Handle(context.Background(), MessageCreated{MessageID: 1, ConversationID: 1, Sequence: 1, SenderID: 1, Content: "x", RecipientIDs: []uint64{2, 3}})
	if err == nil || len(d.calls) != 2 {
		t.Fatalf("error=%v calls=%d, want error and both recipients attempted", err, len(d.calls))
	}
}

type fakeDeadLetters struct {
	records  []ConsumerRecord
	failures int
	calls    int
	cancel   context.CancelFunc
}

func (s *fakeDeadLetters) Write(ctx context.Context, r ConsumerRecord, cause error) error {
	s.calls++
	if cause == nil {
		panic("missing failure cause")
	}
	if s.cancel != nil {
		s.cancel()
		return errors.New("sink down")
	}
	if s.failures > 0 {
		s.failures--
		return errors.New("sink down")
	}
	s.records = append(s.records, r)
	return nil
}
func TestPoisonRecordArchivedBeforeContinuing(t *testing.T) {
	for _, payload := range []string{"broken", `{}`, `{"message_id":1,"conversation_id":1,"sequence":1,"sender_id":1,"content":"x","recipient_ids":[0]}`} {
		t.Run(payload, func(t *testing.T) {
			r := &fakeReader{records: []ConsumerRecord{{Value: []byte(payload)}, {Value: []byte(`{"message_id":2,"conversation_id":1,"sequence":1,"sender_id":1,"content":"x","recipient_ids":[3]}`)}}}
			sink := &fakeDeadLetters{failures: 2}
			d := &fakeDialer{}
			c := NewConsumer(r, NewService(&fakeRoutes{routes: map[string]string{"3": "a"}}, d, time.Second), sink)
			c.retryDelay = time.Millisecond
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			r.cancel = cancel
			_ = c.Run(ctx)
			if r.commits != 2 || sink.calls != 3 || len(sink.records) != 1 || string(sink.records[0].Value) != payload || len(d.calls) != 1 {
				t.Fatalf("commits=%d sink=%+v delivery=%d", r.commits, sink, len(d.calls))
			}
		})
	}
}

type alwaysFailDialer struct{ fakeDialer }

func (d *alwaysFailDialer) Deliver(ctx context.Context, address string, id uint64, req *imv1.DeliverMessageRequest) error {
	d.calls = append(d.calls, deliveryCall{userID: id})
	if id == 2 {
		return errors.New("permanent failure")
	}
	return nil
}
func TestBoundedRetryOnlyFailedRecipientsAndSinkRetry(t *testing.T) {
	r := &fakeReader{record: ConsumerRecord{Value: []byte(`{"message_id":1,"conversation_id":1,"sequence":1,"sender_id":1,"content":"x","recipient_ids":[2,3]}`)}}
	d := &alwaysFailDialer{}
	sink := &fakeDeadLetters{failures: 2}
	c := NewConsumer(r, NewService(&fakeRoutes{routes: map[string]string{"2": "a", "3": "b"}}, d, time.Second), sink)
	c.retryDelay = time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	r.cancel = cancel
	_ = c.Run(ctx)
	counts := map[uint64]int{}
	for _, call := range d.calls {
		counts[call.userID]++
	}
	if counts[2] != 3 || counts[3] != 1 || sink.calls != 3 || r.commits != 1 {
		t.Fatalf("attempts=%v sink calls=%d commits=%d", counts, sink.calls, r.commits)
	}
}
func TestDeadLetterFailureNeverCommits(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	r := &fakeReader{record: ConsumerRecord{Value: []byte("bad")}}
	c := NewConsumer(r, nil, &fakeDeadLetters{cancel: cancel})
	c.retryDelay = time.Millisecond
	if err := c.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if r.commits != 0 {
		t.Fatal("unarchived record committed")
	}
}
func TestMissingDeadLetterSinkFailsClosed(t *testing.T) {
	r := &fakeReader{record: ConsumerRecord{Value: []byte("bad")}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := NewConsumer(r, nil).Run(ctx)
	if err == nil || errors.Is(err, context.DeadlineExceeded) || r.commits != 0 {
		t.Fatalf("err=%v commits=%d", err, r.commits)
	}
}

type captureKafkaWriter struct {
	records []kafka.Message
	err     error
}

func (w *captureKafkaWriter) WriteMessages(_ context.Context, records ...kafka.Message) error {
	w.records = append(w.records, records...)
	return w.err
}
func TestKafkaDeadLetterPreservesSourceAndBytes(t *testing.T) {
	w := &captureKafkaWriter{err: errors.New("broker unavailable")}
	sink := &KafkaDeadLetterSink{writer: w}
	record := ConsumerRecord{Value: []byte{0xff, 0, 1}, message: kafka.Message{Topic: "original", Partition: 3, Offset: 42}}
	if err := sink.Write(context.Background(), record, errors.New("bad json")); !errors.Is(err, w.err) {
		t.Fatalf("write error = %v", err)
	}
	var envelope DeadLetter
	if err := json.Unmarshal(w.records[0].Value, &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Topic != "original" || envelope.Partition != 3 || envelope.Offset != 42 || envelope.Error != "bad json" || !bytes.Equal(envelope.Value, record.Value) {
		t.Fatalf("envelope = %+v", envelope)
	}
}

type blockingRoutes struct{}

func (blockingRoutes) Get(ctx context.Context, _ string) (string, bool, error) {
	<-ctx.Done()
	return "", false, ctx.Err()
}
func TestRouteLookupDeadlineAndConsumerCancellation(t *testing.T) {
	s := NewService(blockingRoutes{}, &fakeDialer{}, time.Millisecond)
	start := time.Now()
	if err := s.Handle(context.Background(), MessageCreated{RecipientIDs: []uint64{2}}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("route deadline: %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("route deadline exceeded")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := NewConsumer(nil, nil)
	if err := c.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}
