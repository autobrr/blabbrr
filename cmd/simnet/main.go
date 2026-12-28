package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/s0up4200/blabbrr/internal/simnet"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "simnet:", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	archive := simnet.OldChats("silt")
	archive.TextLogs = true
	server, err := simnet.Listen(ctx, "127.0.0.1:0", simnet.Options{
		Accounts:  map[string]string{"silt": "correct horse battery"},
		Upstreams: []simnet.Upstream{{Name: "Lantern", Host: "irc.lantern.test", Port: 6697, Nick: "silt", State: "connected", Channels: []string{"#workshop [joined]"}, Archive: archive}},
	})
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(os.Stdout, server.Addr()); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}
