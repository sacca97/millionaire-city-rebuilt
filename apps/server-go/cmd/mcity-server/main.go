// Command mcity-server is the standalone offline Millionaire City server.
package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"mcity/web"
)

func main() {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)

	cfg, err := web.ConfigFromEnv()
	var server *web.Server
	if err == nil {
		server, err = web.Start(cfg)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "[mcity] Failed to start server: %v\n", err)
		os.Exit(1)
	}
	<-signals
	server.Stop()
}
