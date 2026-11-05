package historico

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/cotizaciones"
)

var (
	// ErrSinDatos: el proveedor respondió, pero no hay barras para ese ticker y rango.
	ErrSinDatos = errors.New("no hay histórico para este ticker en el rango pedido")
	// ErrProveedorNoDisponible: el proveedor no respondió y no hay histórico guardado.
	ErrProveedorNoDisponible = errors.New("el proveedor de datos de mercado no responde y no hay histórico guardado")
)

// Config del servicio de histórico.
type Config struct {
	// TTLRespaldo: cuánto vive la clave en Redis para responder si el proveedor falla.
	TTLRespaldo time.Duration
	// TimeoutProveedor: espera máxima por cada consulta al proveedor.
	TimeoutProveedor time.Duration
}

// Servicio sirve el histórico desde la caché y consulta al proveedor cuando vence.
type Servicio struct {
	proveedor ProveedorHistorico
	cache     Cache
	cfg       Config
	log       *slog.Logger
	ahora     func() time.Time
	vuelos    singleflight.Group
}

// Opcion personaliza el servicio.
type Opcion func(*Servicio)

// ConReloj reemplaza la hora actual.
func ConReloj(ahora func() time.Time) Opcion { return func(s *Servicio) { s.ahora = ahora } }

// ConLogger reemplaza el logger.
func ConLogger(l *slog.Logger) Opcion { return func(s *Servicio) { s.log = l } }

// NuevoServicio crea el servicio.
func NuevoServicio(p ProveedorHistorico, c Cache, cfg Config, opciones ...Opcion) *Servicio {
	s := &Servicio{proveedor: p, cache: c, cfg: cfg, log: slog.Default(), ahora: ahoraUTC}
	for _, o := range opciones {
		o(s)
	}
	return s
}

// Consultar devuelve el histórico de un ticker en un rango.
func (s *Servicio) Consultar(ctx context.Context, ticker, textoRango string) (Historico, error) {
	tickers, err := cotizaciones.NormalizarTickers([]string{ticker})
	if err != nil {
		return Historico{}, err
	}
	ticker = tickers[0]
	rango, err := ParsearRango(textoRango)
	if err != nil {
		return Historico{}, err
	}
	def := definiciones[rango]

	guardado, hay, err := s.cache.Leer(ctx, ticker, rango)
	if err != nil {
		s.log.Warn("no se pudo leer la caché de histórico", "error", err)
		hay = false
	}
	if hay && s.ahora().Sub(guardado.ObtenidoEn) < def.frescura {
		s.log.Info("consulta de histórico", "ticker", ticker, "rango", rango, "desdeCache", true)
		return guardado, nil
	}

	v, err, _ := s.vuelos.Do(ticker+":"+string(rango), func() (any, error) {
		return s.pedir(ctx, ticker, rango, def)
	})
	s.log.Info("consulta de histórico", "ticker", ticker, "rango", rango, "desdeCache", false,
		"falloProveedor", err != nil && !errors.Is(err, ErrSinDatos))
	switch {
	case err == nil:
		return v.(Historico), nil
	case errors.Is(err, ErrSinDatos):
		return Historico{}, err
	case hay:
		s.log.Warn("el proveedor de histórico no respondió; se usa el último guardado", "ticker", ticker, "error", err)
		guardado.Desactualizado = true
		return guardado, nil
	default:
		s.log.Warn("el proveedor de histórico no respondió y no hay dato guardado", "ticker", ticker, "error", err)
		return Historico{}, ErrProveedorNoDisponible
	}
}

func (s *Servicio) pedir(ctx context.Context, ticker string, rango Rango, def definicion) (Historico, error) {
	ctxProv, cancelar := context.WithTimeout(context.WithoutCancel(ctx), s.cfg.TimeoutProveedor)
	defer cancelar()

	ahora := s.ahora()
	desde := def.atras(ahora)
	serie, err := s.proveedor.Barras(ctxProv, ticker, def.intervalo, desde, ahora)
	if err != nil {
		return Historico{}, err
	}
	barras := filtrar(serie.Barras, def)
	if len(barras) == 0 {
		return Historico{}, ErrSinDatos
	}
	h := Historico{
		Ticker: ticker, Rango: rango, Intervalo: def.intervalo,
		Desde: barras[0].Hora, Hasta: barras[len(barras)-1].Hora,
		Barras: barras, Estadisticas: calcular(barras),
		Fuente: serie.Fuente, ObtenidoEn: ahora,
	}
	if err := s.cache.Guardar(ctxProv, h, s.cfg.TTLRespaldo); err != nil {
		s.log.Warn("no se pudo guardar el histórico en la caché", "error", err)
	}
	return h, nil
}

func ahoraUTC() time.Time { return time.Now().UTC() }
