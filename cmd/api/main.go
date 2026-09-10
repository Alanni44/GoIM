package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"goim/internal/config"
	"goim/internal/health"
	"goim/internal/observability"
)

func main() { run("api") }

func run(service string) {
	configPath := flag.String("config", "configs/config.example.yaml", "configuration file")
	flag.Parse()
	c, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	server := &http.Server{Addr: c.HTTPAddr, Handler: observability.Handler(http.NotFoundHandler(), observability.NewMetrics(), observability.NewHealth())}
	log.Printf("%s health server listening on %s", service, c.HTTPAddr)
	if err := health.Run(ctx, server); err != nil {
		log.Fatal(err)
	}
}
