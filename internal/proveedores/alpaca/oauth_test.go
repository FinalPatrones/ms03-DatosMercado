package alpaca_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/historico"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/proveedores/alpaca"
)

// alpacaFalso sirve el token OAuth2 y la API de datos en un mismo servidor.
type alpacaFalso struct {
	t           *testing.T
	tokens      atomic.Int32
	expiraEn    int
	rechazarUno atomic.Bool // responde 401 a la siguiente petición de datos
	errorToken  int         // si no es 0, el servidor de tokens responde este código
	datos       http.HandlerFunc
}

func (a *alpacaFalso) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1/oauth2/token" {
		if err := r.ParseForm(); err != nil || r.PostForm.Get("grant_type") != "client_credentials" ||
			r.PostForm.Get("client_id") != "cliente" || r.PostForm.Get("client_secret") != "secreto" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if a.errorToken != 0 {
			w.WriteHeader(a.errorToken)
			return
		}
		n := a.tokens.Add(1)
		_, _ = fmt.Fprintf(w, `{"access_token":"token-%d","expires_in":%d,"token_type":"Bearer"}`, n, a.expiraEn)
		return
	}
	if r.Header.Get("APCA-API-KEY-ID") != "" {
		a.t.Error("en modo OAuth2 no se deben enviar cabeceras APCA-*")
	}
	esperado := fmt.Sprintf("Bearer token-%d", a.tokens.Load())
	if a.rechazarUno.CompareAndSwap(true, false) || r.Header.Get("Authorization") != esperado {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	a.datos(w, r)
}

func nuevoAlpacaFalso(t *testing.T, expiraEn int, datos http.HandlerFunc) (*alpacaFalso, *alpaca.Proveedor) {
	t.Helper()
	a := &alpacaFalso{t: t, expiraEn: expiraEn, datos: datos}
	s := httptest.NewServer(a)
	t.Cleanup(s.Close)
	p := alpaca.Nuevo(alpaca.Config{URLBase: s.URL, URLAuth: s.URL, ClientID: "cliente", ClientSecret: "secreto"})
	return a, p
}

func snapshotsVacios(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{}`)) }

func TestOAuthReutilizaElToken(t *testing.T) {
	a, p := nuevoAlpacaFalso(t, 900, snapshotsVacios)
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := p.Cotizaciones(context.Background(), []string{"AAPL"}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := a.tokens.Load(); n != 1 {
		t.Fatalf("se esperaba 1 token para 5 consultas, se pidieron %d", n)
	}
}

func TestOAuthRenuevaAntesDeVencer(t *testing.T) {
	// expires_in menor que el margen de 60 s: cada consulta pide un token nuevo.
	a, p := nuevoAlpacaFalso(t, 30, snapshotsVacios)
	for range 2 {
		if _, err := p.Cotizaciones(context.Background(), []string{"AAPL"}); err != nil {
			t.Fatal(err)
		}
	}
	if n := a.tokens.Load(); n != 2 {
		t.Fatalf("se esperaban 2 tokens, se pidieron %d", n)
	}
}

func TestOAuthAnte401RenuevaUnaVez(t *testing.T) {
	a, p := nuevoAlpacaFalso(t, 900, snapshotsVacios)
	if _, err := p.Cotizaciones(context.Background(), []string{"AAPL"}); err != nil {
		t.Fatal(err)
	}
	a.rechazarUno.Store(true)
	if _, err := p.Cotizaciones(context.Background(), []string{"AAPL"}); err != nil {
		t.Fatalf("tras un 401 debía renovar y reintentar: %v", err)
	}
	if n := a.tokens.Load(); n != 2 {
		t.Fatalf("se esperaban 2 tokens, se pidieron %d", n)
	}
}

func TestOAuthServidorDeTokensFalla(t *testing.T) {
	a, p := nuevoAlpacaFalso(t, 900, snapshotsVacios)
	a.errorToken = http.StatusInternalServerError
	_, err := p.Cotizaciones(context.Background(), []string{"AAPL"})
	if err == nil || !strings.Contains(err.Error(), "servidor de tokens respondió 500") {
		t.Fatalf("error inesperado: %v", err)
	}
	if strings.Contains(err.Error(), "secreto") {
		t.Fatal("el error no debe incluir el secreto")
	}
}

func TestOAuthTokenSinAccessToken(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"expires_in":900}`))
	}))
	t.Cleanup(s.Close)
	p := alpaca.Nuevo(alpaca.Config{URLBase: s.URL, URLAuth: s.URL + "/token-propio", ClientID: "c", ClientSecret: "s"})
	if _, err := p.Cotizaciones(context.Background(), []string{"AAPL"}); err == nil ||
		!strings.Contains(err.Error(), "sin access_token") {
		t.Fatalf("error inesperado: %v", err)
	}
	caido := alpaca.Nuevo(alpaca.Config{URLBase: s.URL, URLAuth: "http://127.0.0.1:1", ClientID: "c", ClientSecret: "s"})
	if _, err := caido.Cotizaciones(context.Background(), []string{"AAPL"}); err == nil {
		t.Fatal("se esperaba error con el servidor de tokens caído")
	}
}

func TestModoAutenticacion(t *testing.T) {
	casos := map[string]alpaca.Config{
		"oauth2":  {ClientID: "c", ClientSecret: "s", KeyID: "k", SecretKey: "s"},
		"llaves":  {KeyID: "k", SecretKey: "s"},
		"ninguna": {ClientID: "c"},
	}
	for esperado, cfg := range casos {
		if got := cfg.ModoAutenticacion(); got != esperado {
			t.Errorf("%+v → %s, se esperaba %s", cfg, got, esperado)
		}
	}
}

func TestBarrasConPaginacion(t *testing.T) {
	var consultas []string
	_, p := nuevoAlpacaFalso(t, 900, func(w http.ResponseWriter, r *http.Request) {
		consultas = append(consultas, r.URL.RawQuery)
		if r.URL.Path != "/v2/stocks/AAPL/bars" {
			t.Errorf("ruta inesperada %s", r.URL.Path)
		}
		if r.URL.Query().Get("page_token") == "" {
			_, _ = w.Write([]byte(`{"bars":[{"t":"2026-11-03T05:00:00Z","o":330,"h":331.5,"l":325.6,"c":331.7,"v":779919}],"symbol":"AAPL","next_page_token":"pag2"}`))
			return
		}
		_, _ = w.Write([]byte(`{"bars":[{"t":"2026-11-04T05:00:00Z","o":341.88,"h":354.47,"l":341.01,"c":349.555,"v":2407575}],"symbol":"AAPL","next_page_token":null}`))
	})
	desde := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	serie, err := p.Barras(context.Background(), "AAPL", historico.Intervalo1Dia, desde, desde.AddDate(0, 0, 4))
	if err != nil {
		t.Fatal(err)
	}
	if len(serie.Barras) != 2 || serie.Fuente != "alpaca-iex" {
		t.Fatalf("serie inesperada: %+v", serie)
	}
	b := serie.Barras[1]
	if !b.Cierre.Equal(decimal.RequireFromString("349.555")) || !b.Maximo.Equal(decimal.RequireFromString("354.47")) ||
		b.Volumen != 2407575 {
		t.Fatalf("barra mal traducida: %+v", b)
	}
	if len(consultas) != 2 || !strings.Contains(consultas[0], "timeframe=1Day") ||
		!strings.Contains(consultas[0], "adjustment=split") || !strings.Contains(consultas[0], "feed=iex") ||
		!strings.Contains(consultas[0], "start=2026-11-01T00%3A00%3A00Z") || !strings.Contains(consultas[1], "page_token=pag2") {
		t.Fatalf("consultas inesperadas: %v", consultas)
	}
}

func TestBarrasError(t *testing.T) {
	_, p := nuevoAlpacaFalso(t, 900, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	if _, err := p.Barras(context.Background(), "AAPL", historico.Intervalo5Min, time.Now(), time.Now()); err == nil {
		t.Fatal("se esperaba error")
	}
}

func TestCalentarPideElTokenPorAdelantado(t *testing.T) {
	a, p := nuevoAlpacaFalso(t, 900, snapshotsVacios)
	if err := p.Calentar(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Cotizaciones(context.Background(), []string{"AAPL"}); err != nil {
		t.Fatal(err)
	}
	if n := a.tokens.Load(); n != 1 {
		t.Fatalf("se esperaba 1 token, se pidieron %d", n)
	}
	sinOAuth := alpaca.Nuevo(alpaca.Config{KeyID: "k", SecretKey: "s"})
	if err := sinOAuth.Calentar(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestElTokenNoDependeDelPlazoDeLaConsulta(t *testing.T) {
	a, p := nuevoAlpacaFalso(t, 900, snapshotsVacios)
	// Una consulta ya vencida falla, pero el token se obtiene igual y queda guardado.
	ctx, cancelar := context.WithCancel(context.Background())
	cancelar()
	_ = p.Calentar(ctx)
	if n := a.tokens.Load(); n != 1 {
		t.Fatalf("el token debía pedirse aunque el contexto estuviera cancelado; tokens=%d", n)
	}
}
