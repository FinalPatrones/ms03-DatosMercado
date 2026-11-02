// Package app lee la configuración y arma ms03: proveedor, caché, servicio y rutas.
package app

import (
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/api"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/cache"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/cotizaciones"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/proveedores/alpaca"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/proveedores/falso"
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
			URLBase:   valor("ALPACA_DATA_URL", alpaca.URLPorDefecto),
			KeyID:     valor("ALPACA_API_KEY_ID", ""),
			SecretKey: valor("ALPACA_API_SECRET_KEY", ""),
			Feed:      valor("ALPACA_FEED", "iex"),
		},
		Cotizaciones: cotizaciones.ConfigPorDefecto(),
	}
	basica, err := strconv.ParseBool(valor("ALPACA_AUTENTICACION_BASICA", "false"))
	if err != nil {
		return cfg, fmt.Errorf("ALPACA_AUTENTICACION_BASICA: %w", err)
	}
	cfg.Alpaca.AutenticacionBasica = basica

	duraciones := []struct {
		clave   string
		destino *time.Duration
	}{
		{"COTIZACIONES_FRESCURA", &cfg.Cotizaciones.Frescura},
		{"COTIZACIONES_TTL_RESPALDO", &cfg.Cotizaciones.TTLRespaldo},
		{"PROVEEDOR_TIMEOUT", &cfg.Cotizaciones.TimeoutProveedor},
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
	return cfg, nil
}

// Construir arma el router. cerrar libera la conexión a Redis.
func Construir(cfg Config, log *slog.Logger) (handler http.Handler, cerrar func(), err error) {
	var proveedor cotizaciones.ProveedorCotizaciones
	switch cfg.Proveedor {
	case "falso":
		log.Warn("PROVEEDOR_COTIZACIONES=falso: se sirven precios de ejemplo, no reales")
		proveedor = falso.ConDatosDeEjemplo()
	default:
		if cfg.Alpaca.KeyID == "" || cfg.Alpaca.SecretKey == "" {
			// Se arranca igual para no romper el despliegue; las consultas responderán 503.
			log.Error("faltan ALPACA_API_KEY_ID / ALPACA_API_SECRET_KEY: las cotizaciones no estarán disponibles")
		}
		proveedor = alpaca.Nuevo(cfg.Alpaca)
	}

	cerrar = func() {}
	var c cotizaciones.Cache
	if cfg.RedisURL == "" {
		log.Warn("REDIS_CACHE_URL vacío: se usa una caché en memoria (solo para desarrollo local)")
		c = cache.NuevaMemoria()
	} else {
		opciones, err := redis.ParseURL(cfg.RedisURL)
		if err != nil {
			return nil, nil, fmt.Errorf("REDIS_CACHE_URL inválida: %w", err)
		}
		cliente := redis.NewClient(opciones)
		cerrar = func() { _ = cliente.Close() }
		c = cache.NuevoRedis(cliente)
	}

	servicio := cotizaciones.NuevoServicio(proveedor, c, cfg.Cotizaciones, cotizaciones.ConLogger(log))

	r := gin.New()
	r.Use(gin.Logger(), gin.Recovery())
	r.GET("/salud", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"servicio": "ms03", "estado": "ok"})
	})
	api.Registrar(r, servicio)
	return r, cerrar, nil
}
