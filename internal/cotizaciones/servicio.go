package cotizaciones

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"
)

// ErrProveedorNoDisponible: el proveedor no respondió y no hay ningún dato
// guardado que devolver (HU-20 CA3 → 503).
var ErrProveedorNoDisponible = errors.New("el proveedor de datos de mercado no responde y no hay cotizaciones guardadas")

// Config ajusta el comportamiento de la caché.
type Config struct {
	// Frescura: edad máxima de un dato para servirlo sin consultar al proveedor.
	Frescura time.Duration
	// TTLRespaldo: cuánto vive la clave en Redis; permite responder con el
	// último dato cuando el proveedor falla.
	TTLRespaldo time.Duration
	// TimeoutProveedor: espera máxima a la respuesta del proveedor.
	TimeoutProveedor time.Duration
}

// ConfigPorDefecto: 10 s de frescura, 24 h de respaldo y 2 s de espera.
func ConfigPorDefecto() Config {
	return Config{Frescura: 10 * time.Second, TTLRespaldo: 24 * time.Hour, TimeoutProveedor: 2 * time.Second}
}

// Resultado de una consulta de varios tickers.
type Resultado struct {
	// Cotizaciones en el orden pedido (frescas o desactualizadas).
	Cotizaciones []Cotizacion
	// NoEncontrados: el proveedor respondió pero no conoce el ticker.
	NoEncontrados []string
	// NoDisponibles: el proveedor falló y nunca hubo dato guardado.
	NoDisponibles []string
}

// Servicio sirve cotizaciones desde la caché y solo consulta al proveedor
// los tickers que faltan o están vencidos, en una sola llamada por lote.
type Servicio struct {
	proveedor ProveedorCotizaciones
	cache     Cache
	cfg       Config
	log       *slog.Logger
	ahora     func() time.Time
	vuelos    singleflight.Group
}

// Opcion personaliza el servicio (útil en pruebas).
type Opcion func(*Servicio)

// ConReloj reemplaza la hora actual.
func ConReloj(ahora func() time.Time) Opcion { return func(s *Servicio) { s.ahora = ahora } }

// ConLogger reemplaza el logger.
func ConLogger(l *slog.Logger) Opcion { return func(s *Servicio) { s.log = l } }

// NuevoServicio crea el servicio.
func NuevoServicio(p ProveedorCotizaciones, c Cache, cfg Config, opciones ...Opcion) *Servicio {
	s := &Servicio{proveedor: p, cache: c, cfg: cfg, log: slog.Default(), ahora: ahoraUTC}
	for _, o := range opciones {
		o(s)
	}
	return s
}

// Consultar devuelve las cotizaciones de los tickers pedidos.
func (s *Servicio) Consultar(ctx context.Context, entrada []string) (Resultado, error) {
	tickers, err := NormalizarTickers(entrada)
	if err != nil {
		return Resultado{}, err
	}

	guardadas, err := s.cache.Leer(ctx, tickers)
	if err != nil {
		// Si Redis falla seguimos sin caché: mejor gastar cuota que no responder.
		s.log.Warn("no se pudo leer la caché de cotizaciones", "error", err)
		guardadas = map[string]Cotizacion{}
	}

	ahora := s.ahora()
	var pedir []string
	for _, t := range tickers {
		if c, ok := guardadas[t]; !ok || ahora.Sub(c.ObtenidoEn) >= s.cfg.Frescura {
			pedir = append(pedir, t)
		}
	}

	nuevas := map[string]Cotizacion{}
	falloProveedor := false
	if len(pedir) > 0 {
		recibidas, err := s.pedirAlProveedor(ctx, pedir)
		if err != nil {
			falloProveedor = true
			s.log.Warn("el proveedor de cotizaciones no respondió; se usa el último dato guardado",
				"tickers", pedir, "error", err)
		}
		for _, c := range recibidas {
			nuevas[c.Ticker] = c
		}
	}
	s.log.Info("consulta de cotizaciones",
		"tickers", len(tickers), "desdeCache", len(tickers)-len(pedir),
		"consultadosAlProveedor", pedir, "falloProveedor", falloProveedor)

	var res Resultado
	for _, t := range tickers {
		if c, ok := nuevas[t]; ok {
			res.Cotizaciones = append(res.Cotizaciones, c)
			continue
		}
		c, hayGuardada := guardadas[t]
		switch {
		case hayGuardada && ahora.Sub(c.ObtenidoEn) < s.cfg.Frescura:
			res.Cotizaciones = append(res.Cotizaciones, c)
		case hayGuardada && falloProveedor:
			c.Desactualizado = true
			res.Cotizaciones = append(res.Cotizaciones, c)
		case falloProveedor:
			res.NoDisponibles = append(res.NoDisponibles, t)
		default:
			// El proveedor respondió sin este ticker: no existe o no cotiza.
			res.NoEncontrados = append(res.NoEncontrados, t)
		}
	}

	if len(res.Cotizaciones) == 0 && len(res.NoDisponibles) > 0 {
		return res, ErrProveedorNoDisponible
	}
	return res, nil
}

// pedirAlProveedor hace una sola llamada para todos los tickers que faltan.
// Las peticiones simultáneas con el mismo lote (varios usuarios del dashboard
// refrescando a la vez) comparten una única llamada al proveedor.
func (s *Servicio) pedirAlProveedor(ctx context.Context, tickers []string) ([]Cotizacion, error) {
	v, err, _ := s.vuelos.Do(strings.Join(tickers, ","), func() (any, error) {
		// La llamada compartida no se cancela si se va el primer cliente.
		ctxProv, cancelar := context.WithTimeout(context.WithoutCancel(ctx), s.cfg.TimeoutProveedor)
		defer cancelar()

		recibidas, err := s.proveedor.Cotizaciones(ctxProv, tickers)
		if err != nil {
			return nil, err
		}
		pedidos := make(map[string]bool, len(tickers))
		for _, t := range tickers {
			pedidos[t] = true
		}
		obtenidoEn := s.ahora()
		listas := make([]Cotizacion, 0, len(recibidas))
		for _, c := range recibidas {
			c.Ticker = strings.ToUpper(c.Ticker)
			if !pedidos[c.Ticker] {
				continue
			}
			c = c.ConDerivados()
			c.ObtenidoEn = obtenidoEn
			c.Desactualizado = false
			listas = append(listas, c)
		}
		if len(listas) > 0 {
			if err := s.cache.Guardar(ctxProv, listas, s.cfg.TTLRespaldo); err != nil {
				s.log.Warn("no se pudo guardar en la caché de cotizaciones", "error", err)
			}
		}
		return listas, nil
	})
	if err != nil {
		return nil, err
	}
	return v.([]Cotizacion), nil
}

func ahoraUTC() time.Time { return time.Now().UTC() }
