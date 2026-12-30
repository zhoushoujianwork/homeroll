// Command rollmori-gateway serves one private family behind an HTTPS proxy.
package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
)

func main() {
	addr := os.Getenv("ROLLMORI_GATEWAY_LISTEN")
	if addr == "" {
		addr = "127.0.0.1:8943"
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		log.Fatal("gateway requires a loopback listen address and local HTTPS proxy")
	}
	pathStyle := os.Getenv("ROLLMORI_GATEWAY_PATH_STYLE")
	if pathStyle != "" && pathStyle != "true" && pathStyle != "false" {
		log.Fatal("invalid addressing mode")
	}
	cfg := connector.CloudSyncConfig{
		Endpoint:        os.Getenv("ROLLMORI_GATEWAY_ENDPOINT"),
		Bucket:          os.Getenv("ROLLMORI_GATEWAY_BUCKET"),
		Region:          os.Getenv("ROLLMORI_GATEWAY_REGION"),
		Prefix:          os.Getenv("ROLLMORI_GATEWAY_PREFIX"),
		PathStyle:       pathStyle == "true",
		AccessKeyID:     os.Getenv("ROLLMORI_GATEWAY_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("ROLLMORI_GATEWAY_SECRET_ACCESS_KEY"),
	}
	gw, err := connector.NewFamilyGateway(cfg, os.Getenv("ROLLMORI_GATEWAY_FAMILY"), os.Getenv("ROLLMORI_GATEWAY_ADMIN"), os.Getenv("ROLLMORI_GATEWAY_STATE"))
	if err != nil {
		log.Fatal(err)
	}
	defer gw.Close()
	srv := &http.Server{Addr: addr, Handler: gw, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Minute, WriteTimeout: 65 * time.Minute, IdleTimeout: time.Minute, MaxHeaderBytes: 32 << 10}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan struct{})
	go func() {
		<-ctx.Done()
		limit, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := srv.Shutdown(limit); err != nil {
			_ = srv.Close()
		}
		close(done)
	}()
	log.Printf("private gateway on %s", addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-done
}
