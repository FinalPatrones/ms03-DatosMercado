package alpaca_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/proveedores/alpaca"
)

func servidor(t *testing.T, manejador http.HandlerFunc) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(manejador)
	t.Cleanup(s.Close)
	return s
}

func ejemplo(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/snapshots.json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestTraduceSnapshotsAlModeloInterno(t *testing.T) {
	cuerpo := ejemplo(t)
	var peticion *http.Request
	s := servidor(t, func(w http.ResponseWriter, r *http.Request) {
		peticion = r
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(cuerpo)
	})
	p := alpaca.Nuevo(alpaca.Config{URLBase: s.URL + "/", KeyID: "id", SecretKey: "secreto"})

	lista, err := p.Cotizaciones(context.Background(), []string{"AAPL", "MSFT", "NODATA", "ZZZZ"})
	if err != nil {
		t.Fatal(err)
	}

	if peticion.URL.Path != "/v2/stocks/snapshots" ||
		peticion.URL.Query().Get("symbols") != "AAPL,MSFT,NODATA,ZZZZ" ||
		peticion.URL.Query().Get("feed") != "iex" {
		t.Fatalf("petición inesperada: %s", peticion.URL)
	}
	if peticion.Header.Get("APCA-API-KEY-ID") != "id" || peticion.Header.Get("APCA-API-SECRET-KEY") != "secreto" {
		t.Fatal("faltan las cabeceras de autenticación")
	}

	if len(lista) != 2 {
		t.Fatalf("se esperaban 2 cotizaciones (los desconocidos se omiten), llegaron %d", len(lista))
	}
	a := lista[0]
	if a.Ticker != "AAPL" || !a.UltimoPrecio.Equal(decimal.RequireFromString("227.48")) ||
		!a.Bid.Equal(decimal.RequireFromString("227.45")) || !a.Ask.Equal(decimal.RequireFromString("227.52")) ||
		a.Volumen != 1843210 || !a.CierreAnterior.Decimal.Equal(decimal.RequireFromString("225.1")) ||
		a.Fuente != "alpaca-iex" {
		t.Fatalf("AAPL mal traducido: %+v", a)
	}
	if !a.PrecioEn.Equal(time.Date(2026, 10, 30, 19, 59, 59, 512345678, time.UTC)) {
		t.Fatalf("precioEn = %v", a.PrecioEn)
	}
	if m := lista[1]; m.Ticker != "MSFT" || !m.Bid.IsZero() || !m.Ask.IsZero() {
		t.Fatalf("MSFT sin ofertas mal traducido: %+v", m)
	}
}

func TestAutenticacionBasicaYFeedSIP(t *testing.T) {
	s := servidor(t, func(w http.ResponseWriter, r *http.Request) {
		usuario, clave, ok := r.BasicAuth()
		if !ok || usuario != "broker" || clave != "secreto" || r.URL.Query().Get("feed") != "sip" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	})
	p := alpaca.Nuevo(alpaca.Config{URLBase: s.URL, KeyID: "broker", SecretKey: "secreto", Feed: "sip", AutenticacionBasica: true})
	lista, err := p.Cotizaciones(context.Background(), []string{"AAPL"})
	if err != nil || len(lista) != 0 {
		t.Fatalf("%v %v", lista, err)
	}
}

func TestErroresDelProveedor(t *testing.T) {
	casos := []struct {
		nombre    string
		manejador http.HandlerFunc
		contiene  string
	}{
		{"no autorizado", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"forbidden"}`))
		}, "403"},
		{"límite de peticiones", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
		}, "429"},
		{"json roto", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"AAPL": `))
		}, "ilegible"},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			s := servidor(t, c.manejador)
			p := alpaca.Nuevo(alpaca.Config{URLBase: s.URL, KeyID: "id", SecretKey: "secreto"})
			_, err := p.Cotizaciones(context.Background(), []string{"AAPL"})
			if err == nil || !strings.Contains(err.Error(), c.contiene) {
				t.Fatalf("se esperaba un error con %q, llegó %v", c.contiene, err)
			}
		})
	}
}

func TestRespetaElTimeoutDelContexto(t *testing.T) {
	s := servidor(t, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
	})
	p := alpaca.Nuevo(alpaca.Config{URLBase: s.URL, KeyID: "id", SecretKey: "secreto"})
	ctx, cancelar := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancelar()
	if _, err := p.Cotizaciones(ctx, []string{"AAPL"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("se esperaba DeadlineExceeded, llegó %v", err)
	}
}

func TestSinCredencialesNoLlamaAAlpaca(t *testing.T) {
	llamado := false
	s := servidor(t, func(http.ResponseWriter, *http.Request) { llamado = true })
	p := alpaca.Nuevo(alpaca.Config{URLBase: s.URL})
	if _, err := p.Cotizaciones(context.Background(), []string{"AAPL"}); !errors.Is(err, alpaca.ErrSinCredenciales) {
		t.Fatalf("se esperaba ErrSinCredenciales, llegó %v", err)
	}
	if llamado {
		t.Fatal("no debía llamar a Alpaca sin llaves")
	}
}

func TestURLInvalidaYServidorCaido(t *testing.T) {
	p := alpaca.Nuevo(alpaca.Config{URLBase: "://mal", KeyID: "id", SecretKey: "secreto"})
	if _, err := p.Cotizaciones(context.Background(), []string{"AAPL"}); err == nil {
		t.Fatal("se esperaba error con URL inválida")
	}
	s := httptest.NewServer(http.NotFoundHandler())
	url := s.URL
	s.Close()
	p = alpaca.Nuevo(alpaca.Config{URLBase: url, KeyID: "id", SecretKey: "secreto"})
	if _, err := p.Cotizaciones(context.Background(), []string{"AAPL"}); err == nil {
		t.Fatal("se esperaba error con el servidor caído")
	}
}
