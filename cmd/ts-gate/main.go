// ts-gate — the door of a rented TorrServer (package gate). Set by the environment (install/ts-node):
//
//	KINO_URL  KinoGo's address       KINO_KEY  this server's key (Настройки → Администрирование → Аренда TorrServer)
//	TS_URL    the TorrServer         TS_SETTINGS  its settings kept on it, JSON
//	TS_AUTH   TorrServer's own login, "name:password" (none: it has none)
//	LISTEN    ":8080"                DATA_DIR  "/data"
package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"kino-go/gate"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg := gate.Config{Listen: env("LISTEN", ":8080"), Upstream: env("TS_URL", "http://torrserver:8090"),
		Kino: env("KINO_URL", ""), Key: env("KINO_KEY", ""), Auth: env("TS_AUTH", ""), Dir: env("DATA_DIR", "/data")}
	if cfg.Kino == "" || cfg.Key == "" {
		log.Error("KINO_URL and KINO_KEY are required")
		os.Exit(2)
	}
	if s := env("TS_SETTINGS", ""); s != "" {
		if err := json.Unmarshal([]byte(s), &cfg.Settings); err != nil {
			log.Error("TS_SETTINGS", "err", err)
			os.Exit(2)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	g, err := gate.New(cfg, log)
	if err == nil {
		log.Info("ts-gate", "listen", cfg.Listen)
		err = g.Run(ctx)
	}
	if err != nil {
		log.Error("ts-gate", "err", err)
		os.Exit(1)
	}
}
