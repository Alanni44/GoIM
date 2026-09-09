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
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/segmentio/kafka-go"

	"goim/internal/config"
	"goim/internal/health"
	"goim/internal/presence"
	"goim/internal/push"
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
	if redisAddress == "" { redisAddress = "127.0.0.1:6379" }
	redisClient := redis.NewClient(&redis.Options{Addr: redisAddress})
	defer redisClient.Close()
	brokers := os.Getenv("GOIM_KAFKA_BROKERS")
	if brokers == "" { brokers = "127.0.0.1:9092" }
	reader := kafka.NewReader(kafka.ReaderConfig{Brokers: strings.Split(brokers, ","), Topic: "im.message.created", GroupID: "goim-push"})
	defer reader.Close()
	consumer := push.NewConsumer(push.NewKafkaReader(reader), push.NewService(presence.NewRepository(presence.NewRedisStore(redisClient)), push.GRPCDialer{}, 3*time.Second))
	go func() { if err := consumer.Run(ctx); err != nil && ctx.Err() == nil { log.Printf("push consumer: %v", err) } }()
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
