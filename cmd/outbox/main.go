package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"strings"

	"github.com/segmentio/kafka-go"

	"goim/internal/config"
	"goim/internal/health"
	"goim/internal/outbox"
	"goim/internal/repository/mysql"
)

func main() { run("outbox") }

func run(service string) {
	configPath := flag.String("config", "configs/config.example.yaml", "configuration file")
	flag.Parse()
	c, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dsn := os.Getenv("GOIM_MYSQL_DSN")
	if dsn == "" { log.Fatal("GOIM_MYSQL_DSN is required") }
	db, err := mysql.Open(dsn)
	if err != nil { log.Fatalf("open outbox database: %v", err) }
	defer db.Close()
	brokers := os.Getenv("GOIM_KAFKA_BROKERS")
	if brokers == "" { brokers = "127.0.0.1:9092" }
	writer := &kafka.Writer{Addr: kafka.TCP(strings.Split(brokers, ",")...), RequiredAcks: kafka.RequireAll}
	defer writer.Close()
	publisher := outbox.NewPublisher(outbox.NewRepository(db), outbox.NewKafkaProducer(writer), 100)
	go func() { if err := publisher.Run(ctx); err != nil && ctx.Err() == nil { log.Printf("outbox publisher: %v", err) } }()
	server := &http.Server{Addr: c.HTTPAddr, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	})}
	log.Printf("%s health server listening on %s", service, c.HTTPAddr)
	if err := health.Run(ctx, server); err != nil {
		log.Fatal(err)
	}
}
