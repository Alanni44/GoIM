package main

import (
	"context"
	"flag"
	"github.com/redis/go-redis/v9"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"goim/internal/auth"
	"goim/internal/config"
	"goim/internal/conversation"
	"goim/internal/health"
	"goim/internal/observability"
	"goim/internal/repository/mysql"
	"goim/internal/transport/httpapi"
)

func main() { run("api") }

func newHTTPServer(address string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr: address, Handler: handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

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
		log.Fatalf("open API database: %v", err)
	}
	defer db.Close()
	jwtSecret := os.Getenv("GOIM_JWT_SECRET")
	if jwtSecret == "" {
		log.Fatal("GOIM_JWT_SECRET is required")
	}
	tokens := auth.NewTokenManager(jwtSecret, 24*time.Hour)
	authService := auth.NewService(mysql.NewUserRepository(db), tokens)
	conversationService := conversation.NewService(mysql.NewConversationMemberRepository(db))
	redisAddress := os.Getenv("GOIM_REDIS_ADDR")
	if redisAddress == "" {
		redisAddress = "127.0.0.1:6379"
	}
	redisClient := redis.NewClient(&redis.Options{Addr: redisAddress})
	defer redisClient.Close()
	protection := httpapi.NewProtection(httpapi.RedisAttemptStore{Client: redisClient}, 16)
	router := httpapi.NewRouterWithProtection(authService, tokens, nil, protection, conversationService)
	observability.RegisterRoutes(router, observability.NewMetrics(), observability.NewHealthWithProbes(
		observability.Bounded(time.Second, func(ctx context.Context) error { return db.PingContext(ctx) }),
		observability.Bounded(time.Second, func(ctx context.Context) error { return redisClient.Ping(ctx).Err() }),
	))
	server := newHTTPServer(c.HTTPAddr, router)
	log.Printf("%s health server listening on %s", service, c.HTTPAddr)
	if err := health.Run(ctx, server); err != nil {
		log.Fatal(err)
	}
}
