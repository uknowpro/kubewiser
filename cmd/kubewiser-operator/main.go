package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/uknowpro/kubewiser/internal/controller"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

func main() {
	namespace := flag.String("namespace", os.Getenv("POD_NAMESPACE"), "namespace to reconcile")
	poll := flag.Duration("poll-interval", 15*time.Second, "interval between namespaced API lists")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := rest.InClusterConfig()
	if err != nil {
		log.Fatal(err)
	}
	cfg.QPS, cfg.Burst, cfg.Timeout = 3, 6, 10*time.Second
	client, err := dynamic.NewForConfig(cfg)
	if err != nil {
		log.Fatal(err)
	}
	if err := (controller.Controller{Client: client, Namespace: *namespace, PollInterval: *poll}).Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}
