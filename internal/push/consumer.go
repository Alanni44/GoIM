package push

import (
	"context"
	"encoding/json"
	"github.com/segmentio/kafka-go"
	"time"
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
	message, err := r.reader.FetchMessage(ctx)
	return ConsumerRecord{Value: message.Value, message: message}, err
}
func (r *KafkaReader) Commit(ctx context.Context, record ConsumerRecord) error {
	return r.reader.CommitMessages(ctx, record.message)
}

type Consumer struct {
	reader     Reader
	service    *Service
	retryDelay time.Duration
}

func NewConsumer(reader Reader, service *Service) *Consumer {
	return &Consumer{reader: reader, service: service, retryDelay: time.Second}
}
func (c *Consumer) Run(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		record, err := c.reader.Fetch(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := c.waitForRetry(ctx); err != nil {
				return err
			}
			continue
		}
		for {
			var event MessageCreated
			err := json.Unmarshal(record.Value, &event)
			if err == nil {
				err = c.service.Handle(ctx, event)
			}
			if err == nil {
				err = c.reader.Commit(ctx, record)
			}
			if err == nil {
				break
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := c.waitForRetry(ctx); err != nil {
				return err
			}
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
