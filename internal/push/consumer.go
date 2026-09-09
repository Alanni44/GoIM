package push

import (
	"context"
	"encoding/json"
	"fmt"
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
	message, err := r.reader.FetchMessage(ctx)
	return ConsumerRecord{Value: message.Value, message: message}, err
}
func (r *KafkaReader) Commit(ctx context.Context, record ConsumerRecord) error {
	return r.reader.CommitMessages(ctx, record.message)
}

type Consumer struct {
	reader  Reader
	service *Service
}

func NewConsumer(reader Reader, service *Service) *Consumer {
	return &Consumer{reader: reader, service: service}
}
func (c *Consumer) Run(ctx context.Context) error {
	for {
		record, err := c.reader.Fetch(ctx)
		if err != nil {
			return err
		}
		var event MessageCreated
		if err := json.Unmarshal(record.Value, &event); err != nil {
			return fmt.Errorf("decode message-created event: %w", err)
		}
		if err := c.service.Handle(ctx, event); err != nil {
			return err
		}
		if err := c.reader.Commit(ctx, record); err != nil {
			return fmt.Errorf("commit message-created event: %w", err)
		}
	}
}
