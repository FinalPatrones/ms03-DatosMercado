package cache

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/historico"
)

func historicoEjemplo() historico.Historico {
	return historico.Historico{
		Ticker: "AAPL", Rango: historico.Rango1M, Intervalo: historico.Intervalo1Dia,
		Barras:       []historico.Barra{{Hora: time.Date(2026, 11, 4, 5, 0, 0, 0, time.UTC), Cierre: decimal.RequireFromString("349.555")}},
		Estadisticas: historico.Estadisticas{Promedio: decimal.RequireFromString("335.6183")},
	}
}

func TestHistoricoRedis(t *testing.T) {
	mr := miniredis.RunT(t)
	r := NuevoHistoricoRedis(redis.NewClient(&redis.Options{Addr: mr.Addr()}))
	ctx := context.Background()

	if _, hay, err := r.Leer(ctx, "AAPL", historico.Rango1M); hay || err != nil {
		t.Fatalf("sin dato: %v %v", hay, err)
	}
	if err := r.Guardar(ctx, historicoEjemplo(), time.Hour); err != nil {
		t.Fatal(err)
	}
	h, hay, err := r.Leer(ctx, "AAPL", historico.Rango1M)
	if err != nil || !hay || !h.Barras[0].Cierre.Equal(decimal.RequireFromString("349.555")) ||
		!h.Estadisticas.Promedio.Equal(decimal.RequireFromString("335.6183")) {
		t.Fatalf("leído: %+v %v %v", h, hay, err)
	}
	if mr.TTL("hist:AAPL:1M") != time.Hour {
		t.Fatalf("TTL = %v", mr.TTL("hist:AAPL:1M"))
	}
	if err := mr.Set("hist:AAPL:1A", "{roto"); err != nil {
		t.Fatal(err)
	}
	if _, hay, _ := r.Leer(ctx, "AAPL", historico.Rango1A); hay {
		t.Fatal("un dato corrupto se trata como ausente")
	}

	dir := mr.Addr()
	mr.Close()
	caido := NuevoHistoricoRedis(redis.NewClient(&redis.Options{Addr: dir, MaxRetries: -1}))
	if _, _, err := caido.Leer(ctx, "AAPL", historico.Rango1M); err == nil {
		t.Fatal("se esperaba error al leer")
	}
	if err := caido.Guardar(ctx, historicoEjemplo(), time.Hour); err == nil {
		t.Fatal("se esperaba error al guardar")
	}
}

func TestHistoricoMemoria(t *testing.T) {
	m := NuevoHistoricoMemoria()
	ahora := time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)
	m.ahoraFn = func() time.Time { return ahora }
	ctx := context.Background()
	_ = m.Guardar(ctx, historicoEjemplo(), time.Minute)
	if _, hay, _ := m.Leer(ctx, "AAPL", historico.Rango1M); !hay {
		t.Fatal("debía estar")
	}
	ahora = ahora.Add(time.Minute)
	if _, hay, _ := m.Leer(ctx, "AAPL", historico.Rango1M); hay {
		t.Fatal("debía vencer")
	}
}
