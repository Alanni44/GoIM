package push

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/segmentio/kafka-go"
)

type ConsumerRecord struct {
	Value   []byte
	message kafka.Message
}
type Reader interface {
	Fetch(context.Context) (ConsumerRecord, error)
	Commit(context.Context, ConsumerRecord) error
}
type KafkaReader struct{ reader *kafka.Reader }

func NewKafkaReader(reader *kafka.Reader) *KafkaReader { return &KafkaReader{reader: reader} }
func (r *KafkaReader) Fetch(ctx context.Context) (ConsumerRecord, error) {
	m, err := r.reader.FetchMessage(ctx)
	return ConsumerRecord{Value: m.Value, message: m}, err
}
func (r *KafkaReader) Commit(ctx context.Context, record ConsumerRecord) error {
	return r.reader.CommitMessages(ctx, record.message)
}

// DeadLetterSink must acknowledge only after durable storage succeeds.
type DeadLetterSink interface {
	Write(context.Context, ConsumerRecord, error) error
}
type KafkaDeadLetterSink struct {
	writer interface {
		WriteMessages(context.Context, ...kafka.Message) error
	}
}

func NewKafkaDeadLetterSink(writer *kafka.Writer) *KafkaDeadLetterSink {
	return &KafkaDeadLetterSink{writer: writer}
}

// DeadLetter preserves bytes exactly (JSON base64), even for malformed JSON.
type DeadLetter struct {
	Topic     string `json:"topic"`
	Partition int    `json:"partition"`
	Offset    int64  `json:"offset"`
	Error     string `json:"error"`
	Value     []byte `json:"value"`
}

func (s *KafkaDeadLetterSink) Write(ctx context.Context, record ConsumerRecord, cause error) error {
	value, err := json.Marshal(DeadLetter{Topic: record.message.Topic, Partition: record.message.Partition, Offset: record.message.Offset, Error: cause.Error(), Value: record.Value})
	if err != nil {
		return err
	}
	return s.writer.WriteMessages(ctx, kafka.Message{Key: []byte(fmt.Sprintf("%s/%d/%d", record.message.Topic, record.message.Partition, record.message.Offset)), Value: value})
}

type Consumer struct {
	reader     Reader
	service    *Service
	sink       DeadLetterSink
	retryDelay time.Duration
}

func NewConsumer(reader Reader, service *Service, sinks ...DeadLetterSink) *Consumer {
	c := &Consumer{reader: reader, service: service, retryDelay: time.Second}
	if len(sinks) > 0 {
		c.sink = sinks[0]
	}
	return c
}
func (c *Consumer) Run(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		record, err := c.reader.Fetch(ctx)
		if err != nil {
			if err = c.waitForRetry(ctx); err != nil {
				return err
			}
			continue
		}
		var event MessageCreated
		err = json.Unmarshal(record.Value, &event)
		if err == nil {
			err = validateEvent(event)
		}
		if err == nil {
			pending := event.RecipientIDs
			for attempt := 0; attempt < 3; attempt++ {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				pending, err = c.service.handleRecipients(ctx, event, pending)
				if err == nil {
					break
				}
				if attempt < 2 {
					if waitErr := c.waitForRetry(ctx); waitErr != nil {
						return waitErr
					}
				}
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if c.sink == nil {
				return fmt.Errorf("dead-letter sink unavailable; record remains uncommitted: %w", err)
			}
			cause := err
			if err = c.retry(ctx, func(callCtx context.Context) error { return c.sink.Write(callCtx, record, cause) }); err != nil {
				return err
			}
		}
		// Commit retries never rerun delivery or archival for this record.
		if err = c.retry(ctx, func(callCtx context.Context) error { return c.reader.Commit(callCtx, record) }); err != nil {
			return err
		}
	}
}
func validateEvent(e MessageCreated) error {
	if e.MessageID == 0 || e.ConversationID == 0 || e.Sequence == 0 || e.SenderID == 0 || e.Content == "" {
		return errors.New("invalid message-created event: required field missing")
	}
	for _, id := range e.RecipientIDs {
		if id == 0 {
			return errors.New("invalid message-created event: zero recipient")
		}
	}
	return nil
}
func (c *Consumer) retry(ctx context.Context, fn func(context.Context) error) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := fn(callCtx)
		cancel()
		if err == nil {
			return nil
		}
		if err = c.waitForRetry(ctx); err != nil {
			return err
		}
	}
}
func (c *Consumer) waitForRetry(ctx context.Context) error {
	timer := time.NewTimer(c.retryDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
