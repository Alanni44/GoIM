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

	"github.com/redis/go-redis/v9"
	"github.com/segmentio/kafka-go"

	"goim/internal/config"
	"goim/internal/health"
	"goim/internal/observability"
	"goim/internal/presence"
	"goim/internal/push"
	"goim/internal/rpcsecurity"
	"goim/internal/worker"
)

func main() { run("push") }

func run(service string) {
	configPath := flag.String("config", "configs/config.example.yaml", "configuration file")
	flag.Parse()
	c, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	redisAddress := os.Getenv("GOIM_REDIS_ADDR")
	if redisAddress == "" {
		redisAddress = "127.0.0.1:6379"
	}
	redisClient := redis.NewClient(&redis.Options{Addr: redisAddress})
	defer redisClient.Close()
	brokers := os.Getenv("GOIM_KAFKA_BROKERS")
	if brokers == "" {
		brokers = "127.0.0.1:9092"
	}
	reader := kafka.NewReader(kafka.ReaderConfig{Brokers: strings.Split(brokers, ","), Topic: "im.message.created", GroupID: "goim-push"})
	defer reader.Close()
	rpcCredentials, err := rpcsecurity.LoadEnvironment().ClientCredentials()
	if err != nil {
		log.Fatalf("configure RPC security: %v", err)
	}
	dlqTopic := os.Getenv("GOIM_PUSH_DLQ_TOPIC")
	if dlqTopic == "" {
		dlqTopic = "im.message.created.dlq"
	}
	dlqWriter := &kafka.Writer{
		Addr: kafka.TCP(strings.Split(brokers, ",")...), Topic: dlqTopic,
		RequiredAcks: kafka.RequireAll, Async: false,
		WriteTimeout: 10 * time.Second, ReadTimeout: 10 * time.Second,
	}
	defer dlqWriter.Close()
	metrics := observability.NewMetrics()
	consumer := push.NewConsumer(push.NewKafkaReader(reader), push.NewService(presence.NewRepository(presence.NewRedisStore(redisClient)), push.GRPCDialer{Credentials: rpcCredentials}, 3*time.Second, metrics), push.NewKafkaDeadLetterSink(dlqWriter))
	workerErrors := make(chan error, 1)
	go func() { workerErrors <- consumer.Run(ctx) }()
	brokerAddresses := strings.Split(brokers, ",")
	server := &http.Server{Addr: c.HTTPAddr, Handler: observability.NewRouter(metrics, observability.NewHealthWithProbes(
		observability.Bounded(time.Second, func(ctx context.Context) error { return redisClient.Ping(ctx).Err() }),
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
			log.Fatal("push worker: ", workerErr)
		}
		if err != nil {
			log.Fatal(err)
		}
	case workerErr := <-workerErrors:
		shuttingDown := ctx.Err() != nil
		stop()
		if err := <-healthErrors; err != nil {
			log.Printf("push health server: %v", err)
		}
		if workerErr == nil {
			log.Fatal("push worker exited unexpectedly")
		}
		if !shuttingDown || !errors.Is(workerErr, context.Canceled) {
			log.Fatal("push worker: ", workerErr)
		}
	}
}
