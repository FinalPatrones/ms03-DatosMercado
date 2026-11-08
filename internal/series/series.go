// Package series guarda las barras diarias OHLCV de cada acción en db03
// (mdb_mercado) y calcula sus estadísticas por ventana (S5-09, HU-21). La serie
// se descarga de forma incremental: la primera vez se pide un año y medio
// (para la media móvil de 200), y después solo desde la última barra guardada,
// a lo sumo una vez por `Frescura`. Así una consulta no recalcula ni vuelve a
// pedir todo, y ms07 y ms10 leen la misma colección.
package series

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/cotizaciones"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/estadisticas"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/historico"
)

// Almacen es el puerto de persistencia de las barras diarias.
type Almacen interface {
	// Ultima devuelve la hora de la barra más reciente del ticker.
	Ultima(ctx context.Context, ticker string) (time.Time, bool, error)
	// Guardar inserta o reemplaza las barras (clave ticker + hora).
	Guardar(ctx context.Context, ticker string, barras []historico.Barra) error
	// Leer devuelve las barras desde una hora, en orden cronológico.
	Leer(ctx context.Context, ticker string, desde time.Time) ([]historico.Barra, error)
}

// Ventana de las estadísticas en sesiones bursátiles.
type Ventana string

// Ventanas disponibles.
const (
	Ventana1M Ventana = "1M"
	Ventana3M Ventana = "3M"
	Ventana6M Ventana = "6M"
	Ventana1A Ventana = "1A"
)

var sesiones = map[Ventana]int{Ventana1M: 21, Ventana3M: 63, Ventana6M: 126, Ventana1A: 252}

var (
	// ErrVentanaInvalida: la ventana pedida no existe.
	ErrVentanaInvalida = errors.New("ventana inválida: use 1M, 3M, 6M o 1A")
	// ErrSinDatos: ni el proveedor ni db03 tienen barras del ticker.
	ErrSinDatos = errors.New("no hay barras diarias para este ticker")
	// ErrProveedorNoDisponible: el proveedor falló y no hay nada guardado.
	ErrProveedorNoDisponible = errors.New("el proveedor no responde y no hay barras guardadas")
)

// ParsearVentana valida el texto de la ventana.
func ParsearVentana(s string) (Ventana, error) {
	v := Ventana(strings.ToUpper(strings.TrimSpace(s)))
	if _, ok := sesiones[v]; !ok {
		return "", fmt.Errorf("%w (llegó %q)", ErrVentanaInvalida, s)
	}
	return v, nil
}

// Config del servicio.
type Config struct {
	// Frescura: cada cuánto se pide al proveedor lo nuevo de un ticker.
	Frescura time.Duration
	// Historia: cuánto se descarga la primera vez.
	Historia time.Duration
	// TimeoutProveedor: espera máxima por cada consulta al proveedor.
	TimeoutProveedor time.Duration
}

// ConfigPorDefecto: una hora de frescura y año y medio de historia (SMA 200).
func ConfigPorDefecto() Config {
	return Config{Frescura: time.Hour, Historia: 550 * 24 * time.Hour, TimeoutProveedor: 10 * time.Second}
}

// Resultado de las estadísticas de un ticker en una ventana.
type Resultado struct {
	Ticker         string
	Ventana        Ventana
	Desde, Hasta   time.Time
	Resumen        estadisticas.Resumen
	ObtenidoEn     time.Time
	Desactualizado bool
}

// Servicio sincroniza las series y calcula las estadísticas.
type Servicio struct {
	proveedor historico.ProveedorHistorico
	almacen   Almacen
	cfg       Config
	log       *slog.Logger
	ahora     func() time.Time
	vuelos    singleflight.Group

	mu           sync.Mutex
	sincronizado map[string]time.Time
}

// Opcion personaliza el servicio.
type Opcion func(*Servicio)

// ConReloj reemplaza la hora actual.
func ConReloj(ahora func() time.Time) Opcion { return func(s *Servicio) { s.ahora = ahora } }

// ConLogger reemplaza el logger.
func ConLogger(l *slog.Logger) Opcion { return func(s *Servicio) { s.log = l } }

// NuevoServicio crea el servicio.
func NuevoServicio(p historico.ProveedorHistorico, a Almacen, cfg Config, opciones ...Opcion) *Servicio {
	s := &Servicio{
		proveedor: p, almacen: a, cfg: cfg, log: slog.Default(),
		ahora: func() time.Time { return time.Now().UTC() }, sincronizado: map[string]time.Time{},
	}
	for _, o := range opciones {
		o(s)
	}
	return s
}

// Estadisticas de un ticker en una ventana (`1M`, `3M`, `6M`, `1A`).
func (s *Servicio) Estadisticas(ctx context.Context, ticker, textoVentana string) (Resultado, error) {
	tickers, err := cotizaciones.NormalizarTickers([]string{ticker})
	if err != nil {
		return Resultado{}, err
	}
	ticker = tickers[0]
	ventana, err := ParsearVentana(textoVentana)
	if err != nil {
		return Resultado{}, err
	}

	_, errSync, _ := s.vuelos.Do(ticker, func() (any, error) { return nil, s.sincronizar(ctx, ticker) })

	ahora := s.ahora()
	barras, err := s.almacen.Leer(ctx, ticker, ahora.Add(-s.cfg.Historia))
	if err != nil {
		return Resultado{}, fmt.Errorf("leer barras de db03: %w", err)
	}
	if len(barras) == 0 {
		if errSync != nil {
			return Resultado{}, ErrProveedorNoDisponible
		}
		return Resultado{}, ErrSinDatos
	}

	n := min(sesiones[ventana], len(barras))
	enVentana := barras[len(barras)-n:]
	cierres := make([]float64, len(barras))
	for i, b := range barras {
		cierres[i] = b.Cierre.InexactFloat64()
	}
	puntos := make([]estadisticas.Punto, n)
	for i, b := range enVentana {
		puntos[i] = estadisticas.Punto{
			Cierre: b.Cierre.InexactFloat64(), Maximo: b.Maximo.InexactFloat64(),
			Minimo: b.Minimo.InexactFloat64(), Volumen: b.Volumen,
		}
	}
	return Resultado{
		Ticker: ticker, Ventana: ventana,
		Desde: enVentana[0].Hora, Hasta: enVentana[n-1].Hora,
		Resumen:    estadisticas.Calcular(puntos, cierres, true),
		ObtenidoEn: ahora, Desactualizado: errSync != nil,
	}, nil
}

// sincronizar trae del proveedor lo que falta desde la última barra guardada. La
// última se vuelve a pedir porque, con el mercado abierto, la barra del día cambia.
func (s *Servicio) sincronizar(ctx context.Context, ticker string) error {
	ahora := s.ahora()
	s.mu.Lock()
	ultimaVez, ok := s.sincronizado[ticker]
	s.mu.Unlock()
	if ok && ahora.Sub(ultimaVez) < s.cfg.Frescura {
		return nil
	}

	desde := ahora.Add(-s.cfg.Historia)
	ultima, hay, err := s.almacen.Ultima(ctx, ticker)
	if err != nil {
		return fmt.Errorf("leer la última barra de db03: %w", err)
	}
	if hay {
		desde = ultima
	}

	ctxProv, cancelar := context.WithTimeout(context.WithoutCancel(ctx), s.cfg.TimeoutProveedor)
	defer cancelar()
	serie, err := s.proveedor.Barras(ctxProv, ticker, historico.Intervalo1Dia, desde, ahora)
	if err != nil {
		s.log.Warn("no se pudo actualizar la serie diaria; se usa la guardada", "ticker", ticker, "error", err)
		return err
	}
	if len(serie.Barras) > 0 {
		if err := s.almacen.Guardar(ctxProv, ticker, serie.Barras); err != nil {
			return fmt.Errorf("guardar barras en db03: %w", err)
		}
	}
	s.mu.Lock()
	s.sincronizado[ticker] = ahora
	s.mu.Unlock()
	s.log.Info("serie diaria sincronizada", "ticker", ticker, "desde", desde.Format(time.DateOnly),
		"barrasNuevas", len(serie.Barras), "incremental", hay)
	return nil
}
