package app

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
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

func TestConstruirConMongoYEstadisticas(t *testing.T) {
	gin.SetMode(gin.TestMode)
	url := os.Getenv("MONGO_URL_PRUEBAS")
	if url == "" {
		t.Skip("sin MONGO_URL_PRUEBAS")
	}
	cfg, err := ConfigDesdeEntorno(entorno(map[string]string{
		"PROVEEDOR_COTIZACIONES": "falso", "MONGO_URL": strings.TrimSuffix(url, "/") + "/ms03_pruebas_app",
		"SERIES_FRESCURA": "1m",
	}))
	if err != nil || cfg.Series.Frescura != time.Minute {
		t.Fatalf("config: %v %+v", err, cfg.Series)
	}
	h, cerrar, err := Construir(cfg, silencioso)
	if err != nil {
		t.Fatal(err)
	}
	defer cerrar()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/acciones/AAPL/indicadores?ventana=1A", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"volatilidadAnualPct"`) {
		t.Fatalf("→ %d %s", w.Code, w.Body.String())
	}
}

func TestConstruirSinMongoUsaMemoria(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg, _ := ConfigDesdeEntorno(entorno(map[string]string{"PROVEEDOR_COTIZACIONES": "falso"}))
	h, cerrar, err := Construir(cfg, silencioso)
	if err != nil {
		t.Fatal(err)
	}
	defer cerrar()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/acciones/AAPL/indicadores?ventana=3M", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"sesiones":63`) {
		t.Fatalf("→ %d %s", w.Code, w.Body.String())
	}
}

func TestConstruirConMongoInvalida(t *testing.T) {
	cfg, _ := ConfigDesdeEntorno(entorno(map[string]string{"PROVEEDOR_COTIZACIONES": "falso", "MONGO_URL": "http://no-es-mongo"}))
	if _, _, err := Construir(cfg, silencioso); err == nil {
		t.Fatal("se esperaba error")
	}
	cfg, _ = ConfigDesdeEntorno(entorno(map[string]string{"PROVEEDOR_COTIZACIONES": "falso", "MONGO_URL": "mongodb://%zz"}))
	if _, _, err := Construir(cfg, silencioso); err == nil {
		t.Fatal("se esperaba error de URL")
	}
}

func TestConstruirConURLDeRedisInvalida(t *testing.T) {
	cfg, _ := ConfigDesdeEntorno(entorno(map[string]string{"REDIS_CACHE_URL": "http://no-es-redis"}))
	if _, _, err := Construir(cfg, silencioso); err == nil {
		t.Fatal("se esperaba error")
	}
}

func TestConfigStreaming(t *testing.T) {
	cfg, err := ConfigDesdeEntorno(entorno(nil))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.StreamingHabilitado || cfg.Streaming.MaxTickers != 30 || cfg.Alpaca.URLStream != "wss://stream.data.alpaca.markets" ||
		cfg.Alpaca.FeedStream != "iex" || len(cfg.Streaming.Fijos) != 0 {
		t.Fatalf("por defecto: %+v %+v", cfg.Streaming, cfg.Alpaca)
	}
	cfg, err = ConfigDesdeEntorno(entorno(map[string]string{
		"STREAMING_HABILITADO": "false", "STREAMING_MAX_TICKERS": "5", "STREAMING_TICKERS_FIJOS": "spy, fakepaca,",
		"ALPACA_DATA_URL": "https://data.sandbox.alpaca.markets", "ALPACA_STREAM_FEED": "test",
		"STREAMING_INTERVALO_PUBLICACION": "100ms", "STREAMING_INTERVALO_DEMANDA": "1s",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.StreamingHabilitado || cfg.Streaming.MaxTickers != 5 || len(cfg.Streaming.Fijos) != 2 ||
		cfg.Streaming.Fijos[1] != "FAKEPACA" || cfg.Alpaca.URLStream != "wss://stream.data.sandbox.alpaca.markets" ||
		cfg.Alpaca.FeedStream != "test" || cfg.Streaming.IntervaloPublicacion != 100*time.Millisecond ||
		cfg.Streaming.IntervaloDemanda != time.Second {
		t.Fatalf("variables: %+v %+v", cfg.Streaming, cfg.Alpaca)
	}
	for _, vars := range []map[string]string{
		{"STREAMING_HABILITADO": "quizas"}, {"STREAMING_MAX_TICKERS": "0"}, {"STREAMING_TICKERS_FIJOS": "AAPL,1X"},
		{"STREAMING_INTERVALO_DEMANDA": "ya"},
	} {
		if _, err := ConfigDesdeEntorno(entorno(vars)); err == nil {
			t.Errorf("se esperaba error con %v", vars)
		}
	}
}

func TestConstruirPublicaTicksDelStreamingFalso(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mr := miniredis.RunT(t)
	cfg, _ := ConfigDesdeEntorno(entorno(map[string]string{
		"PROVEEDOR_COTIZACIONES": "falso", "REDIS_CACHE_URL": "redis://" + mr.Addr() + "/0",
		"STREAMING_INTERVALO_DEMANDA": "10ms", "STREAMING_INTERVALO_PUBLICACION": "10ms",
	}))
	h, cerrar, err := Construir(cfg, silencioso)
	if err != nil {
		t.Fatal(err)
	}
	defer cerrar()

	// Así se suscribe ms13: SUBSCRIBE ticks.{ticker}. ms03 lo detecta y publica.
	cliente := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer func() { _ = cliente.Close() }()
	sub := cliente.Subscribe(context.Background(), "ticks.AAPL")
	defer func() { _ = sub.Close() }()
	select {
	case msg := <-sub.Channel():
		if !strings.Contains(msg.Payload, `"ticker":"AAPL"`) || !strings.Contains(msg.Payload, `"fuente":"falso"`) {
			t.Fatalf("tick: %s", msg.Payload)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no llegó ningún tick")
	}

	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/salud", nil))
	if !strings.Contains(w.Body.String(), `"conectado":true`) || !strings.Contains(w.Body.String(), `"AAPL"`) {
		t.Fatalf("salud: %s", w.Body.String())
	}
}

func TestConstruirSinStreaming(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mr := miniredis.RunT(t)
	for _, vars := range []map[string]string{
		{"PROVEEDOR_COTIZACIONES": "falso"}, // sin Redis
		{"PROVEEDOR_COTIZACIONES": "falso", "REDIS_CACHE_URL": "redis://" + mr.Addr(), "STREAMING_HABILITADO": "false"},
		{"REDIS_CACHE_URL": "redis://" + mr.Addr()}, // Alpaca sin llaves
	} {
		cfg, _ := ConfigDesdeEntorno(entorno(vars))
		h, cerrar, err := Construir(cfg, silencioso)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/salud", nil))
		cerrar()
		if !strings.Contains(w.Body.String(), `"streaming":null`) {
			t.Fatalf("%v → %s", vars, w.Body.String())
		}
	}
}
