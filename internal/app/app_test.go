package app

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
)

func entorno(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

var silencioso = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestConfigPorDefecto(t *testing.T) {
	cfg, err := ConfigDesdeEntorno(entorno(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Puerto != "8080" || cfg.Proveedor != "alpaca" || cfg.Alpaca.Feed != "iex" ||
		cfg.Cotizaciones.Frescura != 10*time.Second || cfg.Cotizaciones.TTLRespaldo != 24*time.Hour ||
		cfg.Cotizaciones.TimeoutProveedor != 2*time.Second || cfg.RedisURL != "" {
		t.Fatalf("valores por defecto: %+v", cfg)
	}
}

func TestConfigDesdeVariables(t *testing.T) {
	cfg, err := ConfigDesdeEntorno(entorno(map[string]string{
		"PUERTO": "9000", "PROVEEDOR_COTIZACIONES": "FALSO", "ALPACA_CLIENT_ID": "id",
		"ALPACA_CLIENT_SECRET": "s", "ALPACA_AUTH_URL": "https://authx.sandbox.alpaca.markets",
		"ALPACA_DATA_URL": "https://data.sandbox.alpaca.markets", "HISTORICO_TIMEOUT": "8s",
		"COTIZACIONES_FRESCURA": "15s", "COTIZACIONES_TTL_RESPALDO": "12h", "PROVEEDOR_TIMEOUT": "1500ms",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Puerto != "9000" || cfg.Proveedor != "falso" || cfg.Alpaca.ClientID != "id" ||
		cfg.Alpaca.URLAuth != "https://authx.sandbox.alpaca.markets" || cfg.Historico.TimeoutProveedor != 8*time.Second ||
		cfg.Cotizaciones.Frescura != 15*time.Second || cfg.Cotizaciones.TTLRespaldo != 12*time.Hour ||
		cfg.Cotizaciones.TimeoutProveedor != 1500*time.Millisecond {
		t.Fatalf("config: %+v", cfg)
	}
}

func TestConfigOAuth2(t *testing.T) {
	cfg, err := ConfigDesdeEntorno(entorno(map[string]string{
		"ALPACA_CLIENT_ID": "c", "ALPACA_CLIENT_SECRET": "s",
		"ALPACA_DATA_URL": "https://data.sandbox.alpaca.markets", "ALPACA_AUTH_URL": "https://authx.sandbox.alpaca.markets",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Alpaca.ClientID != "c" || cfg.Alpaca.ClientSecret != "s" ||
		cfg.Alpaca.URLAuth != "https://authx.sandbox.alpaca.markets" {
		t.Fatalf("config: %+v", cfg.Alpaca)
	}
	if _, err := ConfigDesdeEntorno(entorno(map[string]string{
		"ALPACA_CLIENT_ID": "c", "ALPACA_CLIENT_SECRET": "s", "ALPACA_DATA_URL": "https://data.sandbox.alpaca.markets",
	})); err == nil || !strings.Contains(err.Error(), "mismo entorno") {
		t.Fatalf("datos de sandbox con tokens de producción debía fallar: %v", err)
	}
}

func TestConfigInvalida(t *testing.T) {
	for _, vars := range []map[string]string{
		{"PROVEEDOR_COTIZACIONES": "polygon"},
		{"COTIZACIONES_FRESCURA": "diez"},
		{"PROVEEDOR_TIMEOUT": "-1s"},
		{"HISTORICO_TIMEOUT": "0s"},
	} {
		if _, err := ConfigDesdeEntorno(entorno(vars)); err == nil {
			t.Errorf("se esperaba error con %v", vars)
		}
	}
}

func TestConstruirConRedisYFalso(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mr := miniredis.RunT(t)
	cfg, _ := ConfigDesdeEntorno(entorno(map[string]string{
		"PROVEEDOR_COTIZACIONES": "falso", "REDIS_CACHE_URL": "redis://" + mr.Addr() + "/0",
	}))
	h, cerrar, err := Construir(cfg, silencioso)
	if err != nil {
		t.Fatal(err)
	}
	defer cerrar()

	for ruta, esperado := range map[string]string{
		"/salud": `"estado":"ok"`, "/cotizaciones?tickers=AAPL": `"AAPL"`, "/historico/AAPL?rango=1M": `"promedio"`,
		"/docs/openapi.json": `"openapi":"3.`,
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, ruta, nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), esperado) {
			t.Fatalf("%s → %d %s", ruta, w.Code, w.Body.String())
		}
	}
	if !mr.Exists("cot:AAPL") || !mr.Exists("hist:AAPL:1M") {
		t.Fatal("no se guardó en Redis")
	}
}

func TestConstruirAlpacaSinLlavesRespondeNoDisponible(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg, _ := ConfigDesdeEntorno(entorno(nil))
	h, cerrar, err := Construir(cfg, silencioso)
	if err != nil {
		t.Fatal(err)
	}
	defer cerrar()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/cotizaciones/AAPL", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("código %d", w.Code)
	}
}

func TestConstruirConURLDeRedisInvalida(t *testing.T) {
	cfg, _ := ConfigDesdeEntorno(entorno(map[string]string{"REDIS_CACHE_URL": "http://no-es-redis"}))
	if _, _, err := Construir(cfg, silencioso); err == nil {
		t.Fatal("se esperaba error")
	}
}
