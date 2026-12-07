// Command xpu-exporter is the always-on counterpart to xpu-smi-tui: it polls
// the same collector and serves the result in Prometheus's text format, so a
// Prometheus + Grafana stack elsewhere on the network gets continuous
// history without anyone needing a terminal open. See pkg/exporter for what
// it exports and, deliberately, what it leaves out.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/travlytle/xpu-smi-tui/pkg/exporter"
	"github.com/travlytle/xpu-smi-tui/pkg/xpu"
)

// AppVersion is set at build time with -ldflags "-X main.AppVersion=...".
var AppVersion = ""

func version() string {
	if AppVersion != "" {
		return AppVersion
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return strings.TrimPrefix(bi.Main.Version, "v")
	}
	return "dev"
}

func main() {
	listen := flag.String("listen", ":9835", "address to serve /metrics on")
	interval := flag.Duration("interval", time.Second, "how often to poll the GPUs")
	idlePoll := flag.String("idle-poll", os.Getenv("XPU_IDLE_POLL"), "Seconds between samples of a runtime-suspended card, which is otherwise left alone because reading it wakes it and roughly doubles its draw: a number, 0 to never wake one, or off to always poll (default 30; also $XPU_IDLE_POLL)")
	gpuOrder := flag.String("gpu-order", os.Getenv("XPU_GPU_ORDER"), "PCI addresses in the order the `device` label numbers GPUs, e.g. 03:00.0,04:00.0 (default: PCI address order)")
	versionFlag := flag.Bool("version", false, "Print version and exit")
	shortVersion := flag.Bool("v", false, "Print version and exit (shorthand)")
	flag.Parse()

	if *versionFlag || *shortVersion {
		fmt.Printf("xpu-exporter version %s\n", version())
		return
	}

	if *interval <= 0 {
		fmt.Fprintln(os.Stderr, "--interval must be positive")
		os.Exit(2)
	}

	idle, err := xpu.ParseIdlePolicy(*idlePoll)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	if err := run(*listen, *interval, idle, xpu.ParseGPUOrder(*gpuOrder)); err != nil {
		log.Fatal(err)
	}
}

func run(listen string, interval time.Duration, idle xpu.IdlePolicy, gpuOrder []string) error {
	col := xpu.NewLiveCollector()
	col.SetIdlePolicy(idle)
	col.SetGPUOrder(gpuOrder)
	defer col.Close()

	reg := prometheus.NewRegistry()
	exp := exporter.New(col, interval, reg)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	expDone := make(chan struct{})
	go func() {
		defer close(expDone)
		exp.Run(ctx)
	}()

	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, "<!doctype html><html><head><title>xpu-exporter</title></head><body><h1>xpu-exporter</h1><p><a href=\"/metrics\">Metrics</a></p></body></html>\n")
	})

	srv := &http.Server{
		Addr:              listen,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Printf("http shutdown: %v", err)
		}
	}()

	log.Printf("xpu-exporter v%s listening on %s (poll every %s, Level Zero Sysman)", version(), listen, interval)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		stop()
		<-shutdownDone
		<-expDone
		return err
	}
	<-shutdownDone
	<-expDone
	return nil
}
