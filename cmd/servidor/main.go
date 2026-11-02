package main

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/app"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	slog.SetDefault(log)
	if err := ejecutar(log); err != nil {
		log.Error("ms03 detenido", "error", err)
		os.Exit(1)
	}
}

func ejecutar(log *slog.Logger) error {
	cfg, err := app.ConfigDesdeEntorno(os.Getenv)
	if err != nil {
		return fmt.Errorf("configuración inválida: %w", err)
	}
	handler, cerrar, err := app.Construir(cfg, log)
	if err != nil {
		return err
	}
	defer cerrar()

	srv := &http.Server{Addr: ":" + cfg.Puerto, Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	log.Info("ms03 escuchando", "puerto", cfg.Puerto, "proveedor", cfg.Proveedor, "feed", cfg.Alpaca.Feed)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
