// kino — KinoGo server.
//
//	kino serve  [-config /etc/kino.json]   run the server
//	kino version
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"kino-go/core"

	_ "kino-go/modules/adult"
	_ "kino-go/modules/iptv"
	_ "kino-go/modules/kinoapi"
	_ "kino-go/modules/kinodb"
	_ "kino-go/modules/radio"
	_ "kino-go/modules/rank"
	_ "kino-go/modules/reactions"
	_ "kino-go/modules/rent"
	_ "kino-go/modules/telegram"
	_ "kino-go/modules/tmdb"
	_ "kino-go/modules/torrserver"
	_ "kino-go/modules/trackers"
	_ "kino-go/modules/watch"
	_ "kino-go/modules/web"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "serve":
		serve(os.Args[2:])
	case "version":
		fmt.Println(core.Version)
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: kino serve [-config /etc/kino.json] | kino version")
	os.Exit(2)
}

func serve(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	cfgPath := fs.String("config", "/etc/kino.json", "config file")
	fs.Parse(args)

	cfg, err := core.LoadConfig(*cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		os.Exit(1)
	}
	log := core.NewLogger(cfg.LogLevel)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	app, err := core.New(ctx, cfg, log)
	if err != nil {
		log.Error("start", "err", err)
		os.Exit(1)
	}
	defer app.Close()
	if err := app.Run(ctx); err != nil {
		log.Error("server", "err", err)
		os.Exit(1)
	}
}
