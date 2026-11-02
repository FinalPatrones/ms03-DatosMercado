package cache

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/cotizaciones"
)

func ejemplo(ticker string) cotizaciones.Cotizacion {
	return cotizaciones.Cotizacion{
		Ticker: ticker, UltimoPrecio: decimal.RequireFromString("227.4812"),
		Spread:     decimal.NewNullDecimal(decimal.RequireFromString("0.07")),
		ObtenidoEn: time.Date(2026, 11, 2, 15, 0, 0, 0, time.UTC),
	}
}

func TestRedisGuardaYLeeConPrecisionCompleta(t *testing.T) {
	mr := miniredis.RunT(t)
	r := NuevoRedis(redis.NewClient(&redis.Options{Addr: mr.Addr()}))
	ctx := context.Background()

	if err := r.Guardar(ctx, []cotizaciones.Cotizacion{ejemplo("AAPL")}, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := mr.Set("cot:ROTO", "{no es json"); err != nil {
		t.Fatal(err)
	}
	leidas, err := r.Leer(ctx, []string{"AAPL", "MSFT", "ROTO"})
	if err != nil {
		t.Fatal(err)
	}
	if len(leidas) != 1 {
		t.Fatalf("solo AAPL debía leerse, llegó %v", leidas)
	}
	a := leidas["AAPL"]
	if !a.UltimoPrecio.Equal(decimal.RequireFromString("227.4812")) || !a.Spread.Valid || a.Capitalizacion.Valid {
		t.Fatalf("dato leído distinto: %+v", a)
	}
	if mr.TTL("cot:AAPL") != time.Hour {
		t.Fatalf("TTL = %v", mr.TTL("cot:AAPL"))
	}
}

func TestRedisCaidoDevuelveError(t *testing.T) {
	mr := miniredis.RunT(t)
	r := NuevoRedis(redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1}))
	mr.Close()
	ctx := context.Background()
	if _, err := r.Leer(ctx, []string{"AAPL"}); err == nil {
		t.Fatal("se esperaba error al leer")
	}
	if err := r.Guardar(ctx, []cotizaciones.Cotizacion{ejemplo("AAPL")}, time.Hour); err == nil {
		t.Fatal("se esperaba error al guardar")
	}
}

func TestMemoriaRespetaElTTL(t *testing.T) {
	m := NuevaMemoria()
	ahora := time.Date(2026, 11, 2, 15, 0, 0, 0, time.UTC)
	m.ahoraFn = func() time.Time { return ahora }
	ctx := context.Background()

	if err := m.Guardar(ctx, []cotizaciones.Cotizacion{ejemplo("AAPL")}, time.Minute); err != nil {
		t.Fatal(err)
	}
	if leidas, _ := m.Leer(ctx, []string{"AAPL", "MSFT"}); len(leidas) != 1 {
		t.Fatalf("se esperaba AAPL: %v", leidas)
	}
	ahora = ahora.Add(time.Minute)
	if leidas, _ := m.Leer(ctx, []string{"AAPL"}); len(leidas) != 0 {
		t.Fatal("la entrada debía vencer")
	}
}
