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

	"google.golang.org/grpc"

	imv1 "goim/api/proto/im/v1"
	"goim/internal/config"
	"goim/internal/health"
	"goim/internal/message"
	"goim/internal/observability"
	"goim/internal/repository/mysql"
	"goim/internal/rpcsecurity"
)

func main() { run("message") }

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
		log.Fatalf("open message database: %v", err)
	}
	defer db.Close()
	listener, err := net.Listen("tcp", c.Message.GRPCAddr)
	if err != nil {
		log.Fatalf("listen Message gRPC: %v", err)
	}
	metrics := observability.NewMetrics()
	rpcOptions, err := rpcsecurity.LoadEnvironment().ServerOptions("gateway")
	if err != nil {
		log.Fatalf("configure RPC security: %v", err)
	}
	grpcServer := grpc.NewServer(rpcOptions...)
	imv1.RegisterMessageServiceServer(grpcServer, message.NewGRPCServer(message.NewService(mysql.NewMessageRepository(db), metrics)))
	grpcErrors := make(chan error, 1)
	go func() { grpcErrors <- grpcServer.Serve(listener) }()
	server := &http.Server{Addr: c.HTTPAddr, Handler: observability.NewRouter(metrics, observability.NewHealthWithProbes(observability.Bounded(time.Second, func(ctx context.Context) error { return db.PingContext(ctx) })))}
	healthErrors := make(chan error, 1)
	go func() { healthErrors <- health.Run(ctx, server) }()
	log.Printf("%s Message gRPC listening on %s; health server listening on %s", service, c.Message.GRPCAddr, c.HTTPAddr)
	shutdown := func(healthAlreadyJoined bool) {
		grpcServer.GracefulStop()
		if err := <-grpcErrors; err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			log.Fatal(err)
		}
		if !healthAlreadyJoined {
			if err := <-healthErrors; err != nil {
				log.Fatal(err)
			}
		}
	}
	select {
	case <-ctx.Done():
		shutdown(false)
	case err := <-grpcErrors:
		if err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			log.Fatal(err)
		}
		stop()
		if healthErr := <-healthErrors; healthErr != nil {
			log.Fatal(healthErr)
		}
	case err := <-healthErrors:
		if err != nil {
			log.Fatal(err)
		}
		if ctx.Err() == nil {
			log.Fatal("message health server exited unexpectedly")
		}
		shutdown(true)
	}
}
