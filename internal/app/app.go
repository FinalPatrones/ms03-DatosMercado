// Package app lee la configuración y arma ms03: proveedor, caché, servicio y rutas.
package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/api"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/cache"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/cotizaciones"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/historico"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/proveedores/alpaca"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/proveedores/falso"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/series"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/ticks"
)

// Config de ms03. Los secretos llegan por variables de entorno desde Infisical
// (/ms03) y la URL de Redis desde ms03.datos.env; nunca van en el código.
type Config struct {
	Puerto string
	// Proveedor: "alpaca" (por defecto) o "falso" (datos fijos, para local y pruebas).
	Proveedor string
	Alpaca    alpaca.Config
	// RedisURL vacío → caché en memoria (solo para desarrollo local).
	RedisURL     string
	Cotizaciones cotizaciones.Config
	Historico    historico.Config
	// Streaming de ticks hacia ticks.{ticker} (HU-23). Requiere REDIS_CACHE_URL.
	StreamingHabilitado bool
	Streaming           ticks.Config
	// MongoURL de db03 (mdb_mercado), en ms03.datos.env; vacío → series en memoria.
	MongoURL string
	Series   series.Config
}

// ConfigDesdeEntorno lee las variables de entorno con sus valores por defecto.
func ConfigDesdeEntorno(getenv func(string) string) (Config, error) {
	valor := func(clave, porDefecto string) string {
		if v := strings.TrimSpace(getenv(clave)); v != "" {
			return v
		}
		return porDefecto
	}
	cfg := Config{
		Puerto:    valor("PUERTO", "8080"),
		Proveedor: strings.ToLower(valor("PROVEEDOR_COTIZACIONES", "alpaca")),
		RedisURL:  valor("REDIS_CACHE_URL", ""),
		Alpaca: alpaca.Config{
			URLBase:      valor("ALPACA_DATA_URL", alpaca.URLPorDefecto),
			URLAuth:      valor("ALPACA_AUTH_URL", alpaca.URLAuthPorDefecto),
			ClientID:     valor("ALPACA_CLIENT_ID", ""),
			ClientSecret: valor("ALPACA_CLIENT_SECRET", ""),
			KeyID:        valor("ALPACA_API_KEY_ID", ""),
			SecretKey:    valor("ALPACA_API_SECRET_KEY", ""),
			Feed:         valor("ALPACA_FEED", "iex"),
			URLStream:    valor("ALPACA_STREAM_URL", ""),
			FeedStream:   valor("ALPACA_STREAM_FEED", ""),
		},
		Streaming:    ticks.ConfigPorDefecto(),
		Cotizaciones: cotizaciones.ConfigPorDefecto(),
		Historico:    historico.Config{TTLRespaldo: 24 * time.Hour, TimeoutProveedor: 5 * time.Second},
		MongoURL:     valor("MONGO_URL", ""),
		Series:       series.ConfigPorDefecto(),
	}
	basica, err := strconv.ParseBool(valor("ALPACA_AUTENTICACION_BASICA", "false"))
	if err != nil {
		return cfg, fmt.Errorf("ALPACA_AUTENTICACION_BASICA: %w", err)
	}
	cfg.Alpaca.AutenticacionBasica = basica
	if cfg.Alpaca.URLStream == "" {
		cfg.Alpaca.URLStream = alpaca.URLStreamPara(cfg.Alpaca.URLBase)
	}
	if cfg.Alpaca.FeedStream == "" {
		cfg.Alpaca.FeedStream = cfg.Alpaca.Feed
	}
	if cfg.StreamingHabilitado, err = strconv.ParseBool(valor("STREAMING_HABILITADO", "true")); err != nil {
		return cfg, fmt.Errorf("STREAMING_HABILITADO: %w", err)
	}
	if v := valor("STREAMING_MAX_TICKERS", ""); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return cfg, fmt.Errorf("STREAMING_MAX_TICKERS: %q no es un entero positivo", v)
		}
		cfg.Streaming.MaxTickers = n
	}
	for _, crudo := range strings.Split(valor("STREAMING_TICKERS_FIJOS", ""), ",") {
		if strings.TrimSpace(crudo) == "" {
			continue
		}
		t, err := ticks.NormalizarTicker(crudo)
		if err != nil {
			return cfg, fmt.Errorf("STREAMING_TICKERS_FIJOS: %w", err)
		}
		cfg.Streaming.Fijos = append(cfg.Streaming.Fijos, t)
	}

	duraciones := []struct {
		clave   string
		destino *time.Duration
	}{
		{"COTIZACIONES_FRESCURA", &cfg.Cotizaciones.Frescura},
		{"COTIZACIONES_TTL_RESPALDO", &cfg.Cotizaciones.TTLRespaldo},
		{"PROVEEDOR_TIMEOUT", &cfg.Cotizaciones.TimeoutProveedor},
		{"HISTORICO_TIMEOUT", &cfg.Historico.TimeoutProveedor},
		{"STREAMING_INTERVALO_PUBLICACION", &cfg.Streaming.IntervaloPublicacion},
		{"STREAMING_INTERVALO_DEMANDA", &cfg.Streaming.IntervaloDemanda},
		{"SERIES_FRESCURA", &cfg.Series.Frescura},
	}
	for _, d := range duraciones {
		if v := valor(d.clave, ""); v != "" {
			dur, err := time.ParseDuration(v)
			if err != nil || dur <= 0 {
				return cfg, fmt.Errorf("%s: duración inválida %q (use p. ej. 10s, 2s, 24h)", d.clave, v)
			}
			*d.destino = dur
		}
	}
	if cfg.Proveedor != "alpaca" && cfg.Proveedor != "falso" {
		return cfg, fmt.Errorf("PROVEEDOR_COTIZACIONES: %q no es válido (alpaca o falso)", cfg.Proveedor)
	}
	// Un token del sandbox no sirve en producción ni al revés (responde 401).
	if cfg.Alpaca.ClientID != "" && esSandbox(cfg.Alpaca.URLBase) != esSandbox(cfg.Alpaca.URLAuth) {
		return cfg, fmt.Errorf("ALPACA_DATA_URL (%s) y ALPACA_AUTH_URL (%s) deben ser del mismo entorno (sandbox o producción)",
			cfg.Alpaca.URLBase, cfg.Alpaca.URLAuth)
	}
	return cfg, nil
}

func esSandbox(url string) bool {
	return strings.Contains(strings.ToLower(url), ".sandbox.")
}

// Construir arma el router y arranca el streaming de ticks en segundo plano.
// cerrar detiene el streaming (cierra la sesión con el proveedor) y libera la
// conexión a Redis.
func Construir(cfg Config, log *slog.Logger) (handler http.Handler, cerrar func(), err error) {
	var (
		proveedor    cotizaciones.ProveedorCotizaciones
		proveedorHis historico.ProveedorHistorico
		proveedorTk  ticks.Proveedor
		conLlaves    = true
	)
	switch cfg.Proveedor {
	case "falso":
		log.Warn("PROVEEDOR_COTIZACIONES=falso: se sirven precios de ejemplo, no reales")
		f := falso.ConDatosDeEjemplo()
		proveedor, proveedorHis, proveedorTk = f, f, f
	default:
		a := alpaca.Nuevo(cfg.Alpaca)
		conLlaves = a.Autenticacion() != "ninguna"
		if !conLlaves {
			// Se arranca igual para no romper el despliegue; las consultas responderán 503.
			log.Error("faltan ALPACA_CLIENT_ID / ALPACA_CLIENT_SECRET (o las llaves ALPACA_API_*): " +
				"las cotizaciones no estarán disponibles")
		} else {
			log.Info("proveedor Alpaca", "autenticacion", a.Autenticacion(), "datos", cfg.Alpaca.URLBase, "feed", cfg.Alpaca.Feed)
			// El token se pide al arrancar para que la primera consulta no pague la conexión con authx.
			go func() {
				if err := a.Calentar(context.Background()); err != nil {
					log.Warn("no se pudo obtener el token de Alpaca al arrancar; se reintenta en la primera consulta", "error", err)
				}
			}()
		}
		proveedor, proveedorHis, proveedorTk = a, a, a
	}

	cerrar = func() {}
	var (
		c  cotizaciones.Cache
		ch historico.Cache
		cr redis.UniversalClient
	)
	if cfg.RedisURL == "" {
		log.Warn("REDIS_CACHE_URL vacío: se usa una caché en memoria (solo para desarrollo local)")
		c, ch = cache.NuevaMemoria(), cache.NuevoHistoricoMemoria()
	} else {
		opciones, err := redis.ParseURL(cfg.RedisURL)
		if err != nil {
			return nil, nil, fmt.Errorf("REDIS_CACHE_URL inválida: %w", err)
		}
		cr = redis.NewClient(opciones)
		cerrar = func() { _ = cr.Close() }
		c, ch = cache.NuevoRedis(cr), cache.NuevoHistoricoRedis(cr)
	}

	servicio := cotizaciones.NuevoServicio(proveedor, c, cfg.Cotizaciones, cotizaciones.ConLogger(log))
	servicioHis := historico.NuevoServicio(proveedorHis, ch, cfg.Historico, historico.ConLogger(log))

	almacen, cerrarMongo, err := almacenSeries(cfg.MongoURL, log)
	if err != nil {
		cerrar()
		return nil, nil, err
	}
	cerrarRedis := cerrar
	cerrar = func() { cerrarRedis(); cerrarMongo() }
	servicioSeries := series.NuevoServicio(proveedorHis, almacen, cfg.Series, series.ConLogger(log))

	r := gin.New()
	r.Use(gin.Logger(), gin.Recovery())
	motor, cerrar := arrancarStreaming(cfg, log, proveedorTk, cr, conLlaves, cerrar)
	r.GET("/salud", func(c *gin.Context) {
		respuesta := gin.H{"servicio": "ms03", "estado": "ok", "streaming": nil}
		if motor != nil {
			respuesta["streaming"] = motor.Estado()
		}
		c.JSON(http.StatusOK, respuesta)
	})
	api.Registrar(r, servicio, api.ConEstadisticas(servicioSeries, log))
	api.RegistrarHistorico(r, servicioHis)
	if err := api.RegistrarDocs(r); err != nil {
		cerrar()
		return nil, nil, fmt.Errorf("documentación OpenAPI: %w", err)
	}
	return r, cerrar, nil
}

// arrancarStreaming corre el motor de ticks si hay Redis, credenciales y no está
// deshabilitado. Devuelve el motor (nil si no corre) y el cerrar extendido.
func arrancarStreaming(cfg Config, log *slog.Logger, p ticks.Proveedor, cr redis.UniversalClient, conLlaves bool,
	cerrarRedis func()) (*ticks.Motor, func()) {
	switch {
	case !cfg.StreamingHabilitado:
		log.Info("streaming de ticks deshabilitado (STREAMING_HABILITADO=false)")
		return nil, cerrarRedis
	case cr == nil:
		log.Warn("streaming de ticks apagado: necesita REDIS_CACHE_URL (publica en ticks.{ticker} de db04)")
		return nil, cerrarRedis
	case !conLlaves:
		log.Error("streaming de ticks apagado: faltan las credenciales de Alpaca")
		return nil, cerrarRedis
	}
	motor := ticks.NuevoMotor(p, cache.NuevoPublicadorTicks(cr), cache.NuevaDemandaTicks(cr), cfg.Streaming,
		log.With("componente", "streaming"))
	ctx, parar := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		motor.Ejecutar(ctx)
	}()
	log.Info("streaming de ticks activo", "url", cfg.Alpaca.URLStream, "feed", cfg.Alpaca.FeedStream,
		"fijos", cfg.Streaming.Fijos, "maximo", cfg.Streaming.MaxTickers)
	return motor, func() {
		parar()
		wg.Wait()
		cerrarRedis()
	}
}

// almacenSeries conecta con db03 o, sin MONGO_URL, usa la memoria. El driver
// conecta en la primera operación: si db03 no está, ms03 arranca igual y las
// estadísticas responden null.
func almacenSeries(mongoURL string, log *slog.Logger) (series.Almacen, func(), error) {
	if mongoURL == "" {
		log.Warn("MONGO_URL vacío: las series diarias se guardan en memoria (solo para desarrollo local)")
		return series.NuevoAlmacenMemoria(), func() {}, nil
	}
	u, err := url.Parse(mongoURL)
	if err != nil {
		return nil, nil, fmt.Errorf("MONGO_URL inválida: %w", err)
	}
	base := strings.TrimPrefix(u.Path, "/")
	if base == "" {
		base = "mdb_mercado"
	}
	cliente, err := mongo.Connect(options.Client().ApplyURI(mongoURL).
		SetServerSelectionTimeout(5 * time.Second).SetAppName("ms03"))
	if err != nil {
		return nil, nil, fmt.Errorf("MONGO_URL inválida: %w", err)
	}
	almacen := series.NuevoAlmacenMongo(cliente.Database(base))
	go func() {
		ctx, cancelar := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancelar()
		if err := almacen.CrearIndices(ctx); err != nil {
			log.Warn("no se pudo crear el índice de barras_diarias en db03", "error", err)
		}
	}()
	log.Info("series diarias en db03", "base", base)
	return almacen, func() { _ = cliente.Disconnect(context.Background()) }, nil
}
