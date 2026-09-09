package main

import (
	"context"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"

	imv1 "goim/api/proto/im/v1"
	"goim/internal/auth"
	"goim/internal/config"
	"goim/internal/gateway"
	"goim/internal/health"
	"goim/internal/message"
	"goim/internal/presence"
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
	gatewayID, err := os.Hostname()
	if err != nil {
		gatewayID = "gateway"
	}
	jwtSecret := os.Getenv("GOIM_JWT_SECRET")
	if jwtSecret == "" {
		log.Fatal("GOIM_JWT_SECRET is required")
	}
	manager := gateway.NewManager()
	wsHandler := gateway.NewHandler(manager, auth.NewTokenManager(jwtSecret, 24*time.Hour), gateway.HandlerOptions{
		MessageClient: messageClient,
		Presence:      presence.NewRepository(presence.NewRedisStore(redisClient)),
		GatewayID:     gatewayID,
	})
	listener, err := net.Listen("tcp", c.Gateway.GRPCAddr)
	if err != nil { log.Fatalf("listen Gateway gRPC: %v", err) }
	grpcServer := grpc.NewServer()
	imv1.RegisterGatewayDeliveryServer(grpcServer, gateway.NewGRPCServer(manager))
	go func() { if err := grpcServer.Serve(listener); err != nil { log.Printf("Gateway gRPC: %v", err) } }()
	defer grpcServer.GracefulStop()
	server := &http.Server{Addr: c.HTTPAddr, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			return
		}
		wsHandler.ServeHTTP(w, r)
	})}
	log.Printf("%s health server listening on %s", service, c.HTTPAddr)
	if err := health.Run(ctx, server); err != nil {
		log.Fatal(err)
	}
}
