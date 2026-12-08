package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/uknowpro/kubewiser/internal/buildinfo"
	"github.com/uknowpro/kubewiser/internal/controller"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

func main() {
	namespace := flag.String("namespace", os.Getenv("POD_NAMESPACE"), "namespace to reconcile")
	poll := flag.Duration("poll-interval", 15*time.Second, "interval between namespaced API lists")
	metricsAddress := flag.String("metrics-address", "", "optional address for aggregate Prometheus metrics")
	version := flag.Bool("version", false, "print build version and commit")
	flag.Parse()
	if *version {
		fmt.Printf("kubewiser-operator %s (commit %s; %s/%s)\n", buildinfo.Version, buildinfo.Commit, runtime.GOOS, runtime.GOARCH)
		return
	}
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
	var metrics *controller.Metrics
	if *metricsAddress != "" {
		metrics = &controller.Metrics{}
		listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", *metricsAddress)
		if err != nil {
			log.Fatal(err)
		}
		server := &http.Server{Handler: metrics, ReadHeaderTimeout: 3 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 10 * time.Second}
		defer server.Close()
		go func() {
			if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("metrics server stopped: %v", err)
				stop()
			}
		}()
	}
	if err := (controller.Controller{Client: client, Namespace: *namespace, PollInterval: *poll, Metrics: metrics}).Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}
