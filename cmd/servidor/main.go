package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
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
	// cerrar cierra la sesión de streaming: Alpaca admite una sola conexión por
	// cuenta, así que el contenedor viejo debe soltarla al recrearse.
	defer cerrar()

	ctx, parar := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer parar()

	srv := &http.Server{Addr: ":" + cfg.Puerto, Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	errServidor := make(chan error, 1)
	go func() { errServidor <- srv.ListenAndServe() }()
	log.Info("ms03 escuchando", "puerto", cfg.Puerto, "proveedor", cfg.Proveedor, "feed", cfg.Alpaca.Feed)

	select {
	case err := <-errServidor:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
	}
	log.Info("ms03 apagándose")
	apagar, cancelar := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelar()
	return srv.Shutdown(apagar)
}
