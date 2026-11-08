package cache

import (
	"context"
	"encoding/json"
	"sort"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/ticks"
)

func TestPublicadorYDemandaDeTicks(t *testing.T) {
	mr := miniredis.RunT(t)
	cliente := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	ctx := context.Background()

	// ms13 escucha AAPL y KO con SUBSCRIBE; un PSUBSCRIBE no cuenta como demanda.
	sub := cliente.Subscribe(ctx, CanalTicks("AAPL"), CanalTicks("KO"))
	defer func() { _ = sub.Close() }()
	if _, err := sub.Receive(ctx); err != nil {
		t.Fatal(err)
	}
	psub := cliente.PSubscribe(ctx, "ticks.*")
	defer func() { _ = psub.Close() }()

	demanda := NuevaDemandaTicks(cliente)
	var tickers []string
	limite := time.Now().Add(time.Second)
	for len(tickers) < 2 && time.Now().Before(limite) {
		var err error
		if tickers, err = demanda.Tickers(ctx); err != nil {
			t.Fatal(err)
		}
	}
	sort.Strings(tickers)
	if len(tickers) != 2 || tickers[0] != "AAPL" || tickers[1] != "KO" {
		t.Fatalf("demanda: %v", tickers)
	}

	tick := ticks.Tick{Version: 1, Ticker: "AAPL", Precio: decimal.RequireFromString("189.4215"),
		PrecioEn: time.Date(2026, 11, 9, 15, 0, 0, 0, time.UTC), Fuente: "alpaca-iex"}
	if err := NuevoPublicadorTicks(cliente).Publicar(ctx, []ticks.Tick{tick}); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-sub.Channel():
		var recibido ticks.Tick
		if err := json.Unmarshal([]byte(msg.Payload), &recibido); err != nil {
			t.Fatal(err)
		}
		if msg.Channel != "ticks.AAPL" || !recibido.Precio.Equal(tick.Precio) || recibido.Bid.Valid {
			t.Fatalf("mensaje: %s %+v", msg.Channel, recibido)
		}
	case <-time.After(time.Second):
		t.Fatal("no llegó el tick")
	}
}

func TestTicksConRedisCaido(t *testing.T) {
	mr := miniredis.RunT(t)
	cliente := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
	mr.Close()
	ctx := context.Background()
	if _, err := NuevaDemandaTicks(cliente).Tickers(ctx); err == nil {
		t.Fatal("se esperaba error en la demanda")
	}
	if err := NuevoPublicadorTicks(cliente).Publicar(ctx, []ticks.Tick{{Ticker: "AAPL"}}); err == nil {
		t.Fatal("se esperaba error al publicar")
	}
}
