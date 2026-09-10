package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/segmentio/kafka-go"

	"goim/internal/config"
	"goim/internal/health"
	"goim/internal/observability"
	"goim/internal/outbox"
	"goim/internal/repository/mysql"
	"goim/internal/worker"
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
	if dsn == "" {
		log.Fatal("GOIM_MYSQL_DSN is required")
	}
	db, err := mysql.Open(dsn)
	if err != nil {
		log.Fatalf("open outbox database: %v", err)
	}
	defer db.Close()
	brokers := os.Getenv("GOIM_KAFKA_BROKERS")
	if brokers == "" {
		brokers = "127.0.0.1:9092"
	}
	writer := &kafka.Writer{Addr: kafka.TCP(strings.Split(brokers, ",")...), RequiredAcks: kafka.RequireAll}
	defer writer.Close()
	metrics := observability.NewMetrics()
	publisher := outbox.NewPublisher(outbox.NewRepository(db), outbox.NewKafkaProducer(writer), 100, metrics)
	workerErrors := make(chan error, 1)
	go func() { workerErrors <- publisher.Run(ctx) }()
	brokerAddresses := strings.Split(brokers, ",")
	server := &http.Server{Addr: c.HTTPAddr, Handler: observability.Handler(http.NotFoundHandler(), metrics, observability.NewHealthWithProbes(
		observability.Bounded(time.Second, func(ctx context.Context) error { return db.PingContext(ctx) }),
		observability.Bounded(time.Second, func(ctx context.Context) error {
			conn, err := kafka.DialContext(ctx, "tcp", brokerAddresses[0])
			if err != nil {
				return err
			}
			return conn.Close()
		}),
	))}
	log.Printf("%s health server listening on %s", service, c.HTTPAddr)
	healthErrors := make(chan error, 1)
	go func() { healthErrors <- health.Run(ctx, server) }()
	select {
	case err := <-healthErrors:
		stop()
		if workerErr := worker.Await(ctx, workerErrors); workerErr != nil {
			log.Fatal("outbox worker: ", workerErr)
		}
		if err != nil {
			log.Fatal(err)
		}
	case workerErr := <-workerErrors:
		shuttingDown := ctx.Err() != nil
		stop()
		if err := <-healthErrors; err != nil {
			log.Printf("outbox health server: %v", err)
		}
		if workerErr == nil {
			log.Fatal("outbox worker exited unexpectedly")
		}
		if !shuttingDown || !errors.Is(workerErr, context.Canceled) {
			log.Fatal("outbox worker: ", workerErr)
		}
	}
}
