package outbox

import (
	"context"
	"fmt"
	"github.com/segmentio/kafka-go"
	"goim/internal/observability"
	"time"
)

type Record struct {
	Topic, Key string
	Value      []byte
}
type Producer interface {
	Publish(context.Context, Record) error
}
type KafkaProducer struct{ writer *kafka.Writer }

func NewKafkaProducer(writer *kafka.Writer) *KafkaProducer {
	// Configure before the writer is used: each conversation key must retain
	// one partition even when a topic has multiple partitions.
	writer.Balancer = &kafka.Hash{}
	// PublishOnce waits for each event, so a batch cannot accumulate here.
	writer.BatchSize = 1
	return &KafkaProducer{writer: writer}
}
func (p *KafkaProducer) Publish(ctx context.Context, record Record) error {
	return p.writer.WriteMessages(ctx, kafka.Message{Topic: record.Topic, Key: []byte(record.Key), Value: record.Value})
}

// Publisher sends committed outbox records with at-least-once semantics.
type Publisher struct {
	store        Store
	producer     Producer
	batchSize    int
	pollInterval time.Duration
	metrics      *observability.Metrics
}

func NewPublisher(store Store, producer Producer, batchSize int, metrics ...*observability.Metrics) *Publisher {
	if batchSize < 1 {
		batchSize = 100
	}
	var sink *observability.Metrics
	if len(metrics) > 0 {
		sink = metrics[0]
	}
	return &Publisher{store: store, producer: producer, batchSize: batchSize, pollInterval: 200 * time.Millisecond, metrics: sink}
}

func (p *Publisher) PublishOnce(ctx context.Context) error {
	if p.metrics != nil {
		backlog, err := p.store.Backlog(ctx)
		if err != nil {
			return err
		}
		p.metrics.OutboxBacklog(backlog)
	}
	batch, err := p.store.Claim(ctx, p.batchSize)
	if err != nil {
		return err
	}
	defer batch.Rollback()
	for _, event := range batch.Events() {
		if err := p.producer.Publish(ctx, Record{Topic: event.Topic, Key: event.Key, Value: event.Payload}); err != nil {
			if commitErr := batch.Commit(); commitErr != nil {
				return fmt.Errorf("commit published outbox events: %w", commitErr)
			}
			return fmt.Errorf("publish outbox event %d: %w", event.ID, err)
		}
		if err := batch.MarkPublished(ctx, event.ID); err != nil {
			return err
		}
	}
	if err := batch.Commit(); err != nil {
		return fmt.Errorf("commit published outbox events: %w", err)
	}
	return nil
}
func (p *Publisher) Run(ctx context.Context) error {
	ticker := time.NewTicker(p.pollInterval)
	defer ticker.Stop()
	for {
		if err := p.PublishOnce(ctx); err != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
