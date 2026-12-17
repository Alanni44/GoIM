package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"

	imv1 "goim/api/proto/im/v1"
	"goim/internal/auth"
	"goim/internal/config"
	"goim/internal/conversation"
	"goim/internal/gateway"
	"goim/internal/health"
	"goim/internal/message"
	"goim/internal/observability"
	"goim/internal/presence"
	"goim/internal/ratelimit"
	"goim/internal/repository/mysql"
	"goim/internal/rpcsecurity"
)

func main() { run("gateway") }

func run(service string) {
	configPath := flag.String("config", "configs/config.example.yaml", "configuration file")
	flag.Parse()
	c, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	messageConnection, messageClient, err := message.DialMessageService(ctx, c.Message.GRPCAddr)
	if err != nil {
		log.Fatalf("connect message service: %v", err)
	}
	defer messageConnection.Close()
	redisAddress := os.Getenv("GOIM_REDIS_ADDR")
	if redisAddress == "" {
		redisAddress = "127.0.0.1:6379"
	}
	redisClient := redis.NewClient(&redis.Options{Addr: redisAddress})
	defer redisClient.Close()
	jwtSecret := os.Getenv("GOIM_JWT_SECRET")
	if jwtSecret == "" {
		log.Fatal("GOIM_JWT_SECRET is required")
	}
	dsn := os.Getenv("GOIM_MYSQL_DSN")
	if dsn == "" {
		log.Fatal("GOIM_MYSQL_DSN is required")
	}
	db, err := mysql.Open(dsn)
	if err != nil {
		log.Fatalf("open Gateway database: %v", err)
	}
	defer db.Close()
	metrics := observability.NewMetrics()
	manager := gateway.NewManager()
	wsHandler := gateway.NewHandler(manager, auth.NewTokenManager(jwtSecret, 24*time.Hour), gateway.HandlerOptions{
		MessageClient:       messageClient,
		ConversationService: conversation.NewService(mysql.NewConversationMemberRepository(db)),
		Presence:            presence.NewRepository(presence.NewRedisStore(redisClient)),
		GatewayID:           c.Gateway.AdvertiseAddr,
		Metrics:             metrics,
		Limiter:             ratelimit.NewRedis(redisClient, 100, time.Minute),
	})
	listener, err := net.Listen("tcp", c.Gateway.GRPCAddr)
	if err != nil {
		log.Fatalf("listen Gateway gRPC: %v", err)
	}
	rpcOptions, err := rpcsecurity.LoadEnvironment().ServerOptions("push")
	if err != nil {
		log.Fatalf("configure RPC security: %v", err)
	}
	grpcServer := grpc.NewServer(rpcOptions...)
	imv1.RegisterGatewayDeliveryServer(grpcServer, gateway.NewGRPCServer(manager))
	grpcErrors := make(chan error, 1)
	go func() { grpcErrors <- grpcServer.Serve(listener) }()
	router := gin.New()
	router.RedirectTrailingSlash = false
	observability.RegisterRoutes(router, metrics, observability.NewHealthWithProbes(
		observability.Bounded(time.Second, func(ctx context.Context) error { return redisClient.Ping(ctx).Err() }),
		observability.Bounded(time.Second, func(context.Context) error {
			messageConnection.Connect()
			if messageConnection.GetState() != connectivity.Ready {
				return errors.New("message gRPC unavailable")
			}
			return nil
		}),
	))
	router.NoRoute(wsHandler)
	server := &http.Server{Addr: c.HTTPAddr, Handler: router}
	log.Printf("%s health server listening on %s", service, c.HTTPAddr)
	if err := health.RunWith(ctx, server, func() {
		drainCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := manager.ShutdownAndWait(drainCtx); err != nil {
			log.Printf("Gateway drain: %v", err)
		}
	}); err != nil {
		log.Fatal(err)
	}
	grpcServer.GracefulStop()
	if err := <-grpcErrors; err != nil && !errors.Is(err, grpc.ErrServerStopped) {
		log.Printf("Gateway gRPC: %v", err)
	}
}
