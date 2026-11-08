package ticks

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

var t0 = time.Date(2026, 11, 9, 15, 0, 0, 0, time.UTC)

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func TestNormalizarTicker(t *testing.T) {
	for crudo, esperado := range map[string]string{"aapl": "AAPL", "\tmsft\n": "MSFT", "BRK.B": "BRK.B", "fakepaca": "FAKEPACA"} {
		if got, err := NormalizarTicker(crudo); err != nil || got != esperado {
			t.Errorf("%q → %q, %v", crudo, got, err)
		}
	}
	for _, crudo := range []string{"", "1ABC", ".A", "AB-C", "ABCDEFGHIJK", "ÑU"} {
		if _, err := NormalizarTicker(crudo); err == nil {
			t.Errorf("%q debía ser inválido", crudo)
		}
	}
}

func TestAgregadorCombinaTradeYOferta(t *testing.T) {
	a := NuevoAgregador()
	a.Aplicar(Evento{Tipo: Oferta, Ticker: "AAPL", Bid: d("189.40"), Ask: d("189.45"), En: t0, Fuente: "alpaca-iex"})
	if got := a.Vaciar(); len(got) != 0 {
		t.Fatalf("sin trade no se publica: %+v", got)
	}
	a.Aplicar(Evento{Tipo: Trade, Ticker: "AAPL", Precio: d("189.42"), Tamano: d("3"), En: t0.Add(time.Second),
		Fuente: "alpaca-iex"})
	got := a.Vaciar()
	if len(got) != 1 {
		t.Fatalf("ticks: %+v", got)
	}
	tk := got[0]
	if tk.Version != 1 || !tk.Precio.Equal(d("189.42")) || !tk.Bid.Decimal.Equal(d("189.40")) ||
		!tk.Ask.Decimal.Equal(d("189.45")) || !tk.En.Equal(t0.Add(time.Second)) || tk.Fuente != "alpaca-iex" {
		t.Fatalf("tick: %+v", tk)
	}
	if again := a.Vaciar(); len(again) != 0 {
		t.Fatalf("ya publicado: %+v", again)
	}

	datos, _ := json.Marshal(tk)
	for _, campo := range []string{`"ticker":"AAPL"`, `"precio":"189.42"`, `"bid":"189.4"`, `"version":1`, `"precioEn":`} {
		if !strings.Contains(string(datos), campo) {
			t.Errorf("JSON sin %s: %s", campo, datos)
		}
	}
}

func TestAgregadorIgnoraTradesAtrasadosYTiposDesconocidos(t *testing.T) {
	a := NuevoAgregador()
	a.Aplicar(Evento{Tipo: Trade, Ticker: "MSFT", Precio: d("431"), En: t0})
	a.Aplicar(Evento{Tipo: Trade, Ticker: "MSFT", Precio: d("400"), En: t0.Add(-time.Second)})
	a.Aplicar(Evento{Tipo: Trade, Ticker: "MSFT", Precio: d("0"), En: t0.Add(time.Second)})
	a.Aplicar(Evento{Tipo: TipoEvento(99), Ticker: "MSFT", En: t0.Add(time.Hour)})
	got := a.Vaciar()
	if len(got) != 1 || !got[0].Precio.Equal(d("431")) || !got[0].En.Equal(t0) {
		t.Fatalf("ticks: %+v", got)
	}
}

func TestAgregadorOfertaSinLadoQuedaNulaYOlvidar(t *testing.T) {
	a := NuevoAgregador()
	a.Aplicar(Evento{Tipo: Trade, Ticker: "KO", Precio: d("68.3"), En: t0})
	a.Aplicar(Evento{Tipo: Oferta, Ticker: "KO", Bid: d("0"), Ask: d("68.35"), En: t0})
	a.Aplicar(Evento{Tipo: Trade, Ticker: "TSLA", Precio: d("250"), En: t0})
	got := a.Vaciar()
	if len(got) != 2 || got[0].Ticker != "KO" || got[0].Bid.Valid || !got[0].Ask.Valid {
		t.Fatalf("ticks: %+v", got)
	}
	a.Aplicar(Evento{Tipo: Trade, Ticker: "KO", Precio: d("68.4"), En: t0.Add(time.Second)})
	a.Olvidar([]string{"KO"})
	if got := a.Vaciar(); len(got) != 0 {
		t.Fatalf("KO olvidado: %+v", got)
	}
}

func TestAvisoError(t *testing.T) {
	err := &AvisoError{Codigo: 405, Mensaje: "symbol limit exceeded"}
	if !strings.Contains(err.Error(), "405") {
		t.Fatal(err.Error())
	}
}
