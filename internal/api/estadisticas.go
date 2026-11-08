package api

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/series"
)

// ConsultorEstadisticas es lo que la API necesita de las series diarias (S5-09).
type ConsultorEstadisticas interface {
	Estadisticas(ctx context.Context, ticker, ventana string) (series.Resultado, error)
}

// Opcion configura las rutas de cotizaciones.
type Opcion func(*manejador)

// ConEstadisticas agrega `estadisticas` a /acciones/{ticker}/indicadores.
func ConEstadisticas(e ConsultorEstadisticas, log *slog.Logger) Opcion {
	return func(h *manejador) { h.e, h.log = e, log }
}

// MediasMovilesJSON son las medias móviles simples de los últimos 20, 50 y 200 cierres.
type MediasMovilesJSON struct {
	SMA20  *string `json:"sma20" example:"256.76"`
	SMA50  *string `json:"sma50" example:"248.17"`
	SMA200 *string `json:"sma200" description:"null con menos de 200 sesiones guardadas."`
}

// ComportamientoJSON es el comportamiento medio diario de la ventana (lo usa ms07 para alertar).
type ComportamientoJSON struct {
	RendimientoMedioPct    *string `json:"rendimientoMedioPct" example:"0.2513" description:"Media de cᵢ/cᵢ₋₁ − 1, en %."`
	CambioAbsolutoMedioPct *string `json:"cambioAbsolutoMedioPct" example:"0.8799" description:"Media de |cᵢ/cᵢ₋₁ − 1|, en %: cuánto se mueve un día normal."`
	RangoMedioPct          *string `json:"rangoMedioPct" example:"2.1000" description:"Media de (máximo − mínimo) / cierre, en %."`
	VolumenMedio           *string `json:"volumenMedio" example:"2091500"`
}

// EstadisticasSerieJSON resume la serie diaria guardada en db03 para una ventana.
type EstadisticasSerieJSON struct {
	Ventana              string             `json:"ventana" example:"3M" enum:"1M,3M,6M,1A"`
	Sesiones             int                `json:"sesiones" example:"63" description:"Barras diarias usadas (menos si no hay tanta historia)."`
	Desde                time.Time          `json:"desde"`
	Hasta                time.Time          `json:"hasta"`
	Media                *string            `json:"media" example:"245.14" description:"Media de los cierres."`
	Varianza             *string            `json:"varianza" example:"121.7153" description:"Varianza muestral de los cierres (n − 1)."`
	Desviacion           *string            `json:"desviacion" example:"11.03"`
	VolatilidadDiariaPct *string            `json:"volatilidadDiariaPct" example:"0.9152" description:"Desviación de los rendimientos logarítmicos diarios, en %."`
	VolatilidadAnualPct  *string            `json:"volatilidadAnualPct" example:"14.5290" description:"La diaria × √252, en %."`
	MediasMoviles        MediasMovilesJSON  `json:"mediasMoviles"`
	Entropia             *string            `json:"entropia" example:"2.3937" description:"Entropía de Shannon (bits) de los rendimientos agrupados con la regla de Sturges."`
	EntropiaNormalizada  *string            `json:"entropiaNormalizada" example:"0.8526" description:"Entropía / log₂(intervalos): 0 a 1."`
	Intervalos           int                `json:"intervalos" example:"7"`
	Comportamiento       ComportamientoJSON `json:"comportamiento"`
	Desactualizado       bool               `json:"desactualizado" description:"true si el proveedor falló y son las barras ya guardadas."`
}

func numero(v *float64, factor float64, decimalesTexto int) *string {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
		return nil
	}
	t := strconv.FormatFloat(*v*factor, 'f', decimalesTexto, 64)
	return &t
}

func estadisticasAJSON(r series.Resultado) *EstadisticasSerieJSON {
	e := r.Resumen
	return &EstadisticasSerieJSON{
		Ventana: string(r.Ventana), Sesiones: e.N, Desde: r.Desde, Hasta: r.Hasta,
		Media: numero(e.Media, 1, 2), Varianza: numero(e.Varianza, 1, 4), Desviacion: numero(e.Desviacion, 1, 2),
		VolatilidadDiariaPct: numero(e.VolatilidadPeriodo, 100, 4),
		VolatilidadAnualPct:  numero(e.VolatilidadAnual, 100, 4),
		MediasMoviles: MediasMovilesJSON{
			SMA20: numero(e.MediasMoviles[20], 1, 2), SMA50: numero(e.MediasMoviles[50], 1, 2),
			SMA200: numero(e.MediasMoviles[200], 1, 2),
		},
		Entropia: numero(e.EntropiaBits, 1, 4), EntropiaNormalizada: numero(e.EntropiaNormalizada, 1, 4),
		Intervalos: e.Intervalos,
		Comportamiento: ComportamientoJSON{
			RendimientoMedioPct: numero(e.RendimientoMedio, 100, 4), CambioAbsolutoMedioPct: numero(e.CambioAbsolutoMedio, 100, 4),
			RangoMedioPct: numero(e.RangoMedio, 100, 4), VolumenMedio: numero(e.VolumenMedio, 1, 0),
		},
		Desactualizado: r.Desactualizado,
	}
}

// estadisticasDe responde 400 si la ventana es inválida; si las series fallan,
// los indicadores salen igual con `estadisticas: null`.
func (h *manejador) estadisticasDe(c *gin.Context, ticker string) (*EstadisticasSerieJSON, bool) {
	if h.e == nil {
		return nil, true
	}
	ventana := c.DefaultQuery("ventana", string(series.Ventana3M))
	if _, err := series.ParsearVentana(ventana); err != nil {
		responderError(c, http.StatusBadRequest, "ventana_invalida", err.Error())
		return nil, false
	}
	r, err := h.e.Estadisticas(c.Request.Context(), ticker, strings.ToUpper(ventana))
	if err != nil {
		if !errors.Is(err, series.ErrSinDatos) {
			h.log.Warn("estadísticas no disponibles", "ticker", ticker, "error", err)
		}
		return nil, true
	}
	return estadisticasAJSON(r), true
}
