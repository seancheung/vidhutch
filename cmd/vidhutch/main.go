package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"vidhutch/internal/server"
)

func main() {
	addr := flag.String("listen", env("VIDHUTCH_LISTEN", "127.0.0.1:8080"), "HTTP listen address")
	data := flag.String("data", env("VIDHUTCH_DATA", "./data"), "Library database and thumbnails")
	cache := flag.String("cache", env("VIDHUTCH_CACHE", "./cache"), "Temporary playback cache")
	media := flag.String("media", os.Getenv("VIDHUTCH_MEDIA"), "Allowed read-only mount paths, separated by the OS path list separator")
	flag.Parse()
	app, err := server.New(server.Options{Data: *data, Cache: *cache, Mounts: filepath.SplitList(*media)})
	if err != nil {
		log.Fatal(err)
	}
	defer app.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := &http.Server{Addr: *addr, Handler: app, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second}
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if srv.Shutdown(shutdown) != nil {
			srv.Close()
		}
	}()
	log.Printf("VidHutch listening on %s", *addr)
	if err = srv.ListenAndServe(); err != http.ErrServerClosed {
		log.Fatal(err)
	}
	<-done
}
func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
