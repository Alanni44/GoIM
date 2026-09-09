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

	"google.golang.org/grpc"

	imv1 "goim/api/proto/im/v1"
	"goim/internal/config"
	"goim/internal/health"
	"goim/internal/message"
	"goim/internal/repository/mysql"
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
	grpcServer := grpc.NewServer()
	imv1.RegisterMessageServiceServer(grpcServer, message.NewGRPCServer(message.NewService(mysql.NewMessageRepository(db))))
	grpcErrors := make(chan error, 1)
	go func() { grpcErrors <- grpcServer.Serve(listener) }()
	server := &http.Server{Addr: c.HTTPAddr, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	})}
	healthErrors := make(chan error, 1)
	go func() { healthErrors <- health.Run(ctx, server) }()
	log.Printf("%s Message gRPC listening on %s; health server listening on %s", service, c.Message.GRPCAddr, c.HTTPAddr)
	select {
	case err := <-grpcErrors:
		log.Fatal(err)
	case err := <-healthErrors:
		log.Fatal(err)
	case <-ctx.Done():
		grpcServer.GracefulStop()
		if err := <-grpcErrors; err != nil {
			log.Fatal(err)
		}
		if err := <-healthErrors; err != nil {
			log.Fatal(err)
		}
	}
}
