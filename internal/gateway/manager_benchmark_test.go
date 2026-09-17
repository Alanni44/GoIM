package gateway

import (
	"testing"

	"goim/internal/transport/ws"
)

func BenchmarkManagerDeliver(b *testing.B) {
	manager := NewManager()
	conn := NewConnection("benchmark", newBenchmarkWire(), b.N+1, realClock{})
	if err := manager.Register(1, conn); err != nil {
		b.Fatal(err)
	}
	frame := ws.MessageFrame{Type: ws.TypeMessage, MessageID: 1}
	b.ReportAllocs()
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		if err := manager.Deliver(1, frame); err != nil {
			b.Fatal(err)
		}
	}
}

type benchmarkWire struct{}

func newBenchmarkWire() *benchmarkWire              { return &benchmarkWire{} }
func (*benchmarkWire) ReadMessage() ([]byte, error) { select {} }
func (*benchmarkWire) WriteMessage([]byte) error    { return nil }
func (*benchmarkWire) Close(int, string) error      { return nil }
