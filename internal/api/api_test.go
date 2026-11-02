package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/api"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/cache"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/cotizaciones"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/proveedores/falso"
)

func init() { gin.SetMode(gin.TestMode) }

func router(t *testing.T) (*gin.Engine, *falso.Proveedor) {
	t.Helper()
	prov := falso.ConDatosDeEjemplo()
	cfg := cotizaciones.Config{Frescura: time.Nanosecond, TTLRespaldo: time.Hour, TimeoutProveedor: time.Second}
	s := cotizaciones.NuevoServicio(prov, cache.NuevaMemoria(), cfg,
		cotizaciones.ConLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	r := gin.New()
	api.Registrar(r, s)
	return r, prov
}

func get(t *testing.T, r http.Handler, ruta string, destino any) int {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, ruta, nil))
	if destino != nil {
		if err := json.Unmarshal(w.Body.Bytes(), destino); err != nil {
			t.Fatalf("%s: respuesta no es JSON: %s", ruta, w.Body.String())
		}
	}
	return w.Code
}

func TestCotizacionDeUnTicker(t *testing.T) {
	r, _ := router(t)
	var c map[string]any
	if code := get(t, r, "/cotizaciones/aapl", &c); code != http.StatusOK {
		t.Fatalf("código %d", code)
	}
	esperado := map[string]any{
		"ticker": "AAPL", "ultimoPrecio": "227.48", "bid": "227.45", "ask": "227.52", "spread": "0.07",
		"volumen": float64(1843210), "cierreAnterior": "225.10", "variacion": "2.38", "variacionPct": "1.06",
		"capitalizacion": nil, "desactualizado": false, "fuente": "falso",
	}
	for k, v := range esperado {
		if c[k] != v {
			t.Errorf("%s = %#v, se esperaba %#v", k, c[k], v)
		}
	}
	if _, err := time.Parse(time.RFC3339, c["obtenidoEn"].(string)); err != nil {
		t.Errorf("obtenidoEn no es RFC 3339: %v", c["obtenidoEn"])
	}
}

func TestLoteConDesconocido(t *testing.T) {
	r, _ := router(t)
	var lote api.LoteJSON
	if code := get(t, r, "/cotizaciones?tickers=AAPL,ZZZZ,msft", &lote); code != http.StatusOK {
		t.Fatalf("código %d", code)
	}
	if len(lote.Cotizaciones) != 2 || lote.Cotizaciones[1].Ticker != "MSFT" {
		t.Fatalf("cotizaciones: %+v", lote.Cotizaciones)
	}
	if len(lote.NoEncontrados) != 1 || lote.NoEncontrados[0] != "ZZZZ" || lote.NoDisponibles == nil {
		t.Fatalf("listas: %+v", lote)
	}
	if v := *lote.Cotizaciones[1].Variacion; v != "-2.65" {
		t.Fatalf("variación MSFT = %s", v)
	}
}

func TestIndicadores(t *testing.T) {
	r, _ := router(t)
	var ind api.IndicadoresJSON
	if code := get(t, r, "/acciones/TSLA/indicadores", &ind); code != http.StatusOK {
		t.Fatalf("código %d", code)
	}
	if ind.Ticker != "TSLA" || ind.Volumen != 4021876 || *ind.VariacionPct != "4.91" || ind.Capitalizacion != nil {
		t.Fatalf("indicadores: %+v", ind)
	}
}

func TestErroresDeValidacionYNoEncontrado(t *testing.T) {
	r, _ := router(t)
	casos := []struct {
		ruta   string
		codigo int
		error  string
	}{
		{"/cotizaciones", 400, "tickers_requeridos"},
		{"/cotizaciones?tickers=,,", 400, "tickers_requeridos"},
		{"/cotizaciones?tickers=AAPL,BRK.B", 400, "ticker_invalido"},
		{"/cotizaciones/ABCDEF", 400, "ticker_invalido"},
		{"/cotizaciones/ZZZZ", 404, "ticker_no_encontrado"},
		{"/acciones/ZZZZ/indicadores", 404, "ticker_no_encontrado"},
	}
	for _, c := range casos {
		var e api.ErrorJSON
		if code := get(t, r, c.ruta, &e); code != c.codigo || e.Error != c.error || e.Mensaje == "" {
			t.Errorf("%s → %d %+v, se esperaba %d %s", c.ruta, code, e, c.codigo, c.error)
		}
	}
	muchos := "/cotizaciones?tickers="
	for i := range 51 {
		muchos += string(rune('A'+i/26)) + string(rune('A'+i%26)) + ","
	}
	var e api.ErrorJSON
	if code := get(t, r, muchos, &e); code != 400 || e.Error != "demasiados_tickers" {
		t.Errorf("51 tickers → %d %+v", code, e)
	}
}

func TestProveedorCaido(t *testing.T) {
	r, prov := router(t)
	// Primero AAPL queda guardado; luego el proveedor se cae.
	if code := get(t, r, "/cotizaciones/AAPL", nil); code != 200 {
		t.Fatalf("código %d", code)
	}
	time.Sleep(time.Millisecond)
	prov.FallarCon(errors.New("caído"))

	var c api.CotizacionJSON
	if code := get(t, r, "/cotizaciones/AAPL", &c); code != 200 || !c.Desactualizado {
		t.Fatalf("con dato viejo: %d %+v", code, c)
	}

	var e map[string]any
	if code := get(t, r, "/cotizaciones?tickers=MSFT,KO", &e); code != 503 || e["error"] != "proveedor_no_disponible" {
		t.Fatalf("lote sin datos: %d %v", code, e)
	}
	if code := get(t, r, "/cotizaciones/MSFT", &e); code != 503 {
		t.Fatalf("uno sin datos: %d", code)
	}

	var lote api.LoteJSON
	if code := get(t, r, "/cotizaciones?tickers=AAPL,MSFT", &lote); code != 200 ||
		len(lote.Cotizaciones) != 1 || len(lote.NoDisponibles) != 1 {
		t.Fatalf("lote mixto: %d %+v", code, lote)
	}
}

type consultorRoto struct{}

func (consultorRoto) Consultar(context.Context, []string) (cotizaciones.Resultado, error) {
	return cotizaciones.Resultado{}, errors.New("inesperado")
}

func TestErrorInesperado(t *testing.T) {
	r := gin.New()
	api.Registrar(r, consultorRoto{})
	var e api.ErrorJSON
	if code := get(t, r, "/cotizaciones?tickers=AAPL", &e); code != 500 || e.Error != "error_interno" {
		t.Fatalf("%d %+v", code, e)
	}
}
