// Command goscp is a self-contained, embeddable HTTP file-exchange server —
// a WinSCP-style tool that exchanges files over HTTP with a single binary.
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
	"strconv"
	"syscall"
	"time"

	"goscp/internal/config"
	"goscp/internal/netinfo"
	"goscp/internal/server"
)

// version is overridden at build time via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	cfg, err := config.Load(os.Args[1:])
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		log.Fatalf("config: %v", err)
	}

	srv, err := server.New(cfg)
	if err != nil {
		log.Fatalf("server init: %v", err)
	}

	banner(cfg)

	// Run the listener and wait for either a fatal error or a shutdown signal.
	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	select {
	case err := <-errCh:
		log.Fatalf("server error: %v", err)
	case <-stop:
		log.Println("shutting down…")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			log.Fatalf("graceful shutdown failed: %v", err)
		}
		log.Println("bye")
	}
}

func banner(cfg *config.Config) {
	urls, note := listenURLs(cfg)
	fmt.Println("┌────────────────────────────────────────────────┐")
	fmt.Printf("│  goSCP %-40s│\n", version)
	fmt.Println("│  HTTP file exchange — single offline binary    │")
	fmt.Println("├────────────────────────────────────────────────┤")
	for i, u := range urls {
		label := "Listening :"
		if i > 0 {
			label = "           "
		}
		fmt.Printf("│  %s %-34s│\n", label, truncate(u, 34))
	}
	fmt.Printf("│  Root dir  : %-34s│\n", truncate(cfg.Root, 34))
	fmt.Println("└────────────────────────────────────────────────┘")
	if note != "" {
		fmt.Printf("  %s\n", note)
	}
	// Print the token in full on its own line so it is never truncated.
	fmt.Printf("  Access token: %s\n", cfg.Token)
	if cfg.Password != "" {
		fmt.Println("  Password login: enabled (POST /api/v1/token)")
	}
	fmt.Println()
}

// listenURLs returns the URLs other devices can open, never "localhost": for
// a wildcard bind, one per LAN address of this machine; for a specific --host/--addr, that address.
func listenURLs(cfg *config.Config) (urls []string, note string) {
	host, port, err := net.SplitHostPort(cfg.Addr)
	if err != nil {
		host, port = cfg.Host, strconv.Itoa(cfg.Port)
	}
	if !netinfo.IsWildcard(host) {
		u := "http://" + net.JoinHostPort(host, port)
		if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
			note = "Bound to loopback: only this machine can connect (use --host 0.0.0.0 to share)."
		}
		return []string{u}, note
	}
	for _, a := range netinfo.LANAddrs() {
		urls = append(urls, "http://"+net.JoinHostPort(a.IP.String(), port))
	}
	if len(urls) == 0 {
		return []string{"port " + port + " on all interfaces"},
			"No network address found: connect this machine to a network to reach it from other devices."
	}
	return urls, ""
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}
