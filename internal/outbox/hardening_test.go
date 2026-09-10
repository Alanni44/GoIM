package outbox

import (
	"github.com/segmentio/kafka-go"
	"testing"
)

func TestKafkaProducerKeepsConversationOnOnePartition(t *testing.T) {
	writer := &kafka.Writer{}
	_ = NewKafkaProducer(writer)
	if writer.Balancer == nil {
		t.Fatal("producer has no key balancer")
	}
	first := writer.Balancer.Balance(kafka.Message{Key: []byte("conversation-9")}, 0, 1, 2)
	for range 100 {
		if got := writer.Balancer.Balance(kafka.Message{Key: []byte("conversation-9")}, 0, 1, 2); got != first {
			t.Fatalf("same key moved from %d to %d", first, got)
		}
	}
}
