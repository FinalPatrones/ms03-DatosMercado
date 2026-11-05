package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/historico"
)

// ConsultorHistorico es lo que la API necesita del dominio de histórico.
type ConsultorHistorico interface {
	Consultar(ctx context.Context, ticker, rango string) (historico.Historico, error)
}

// RegistrarHistorico agrega GET /historico/:ticker?rango=.
func RegistrarHistorico(r gin.IRouter, s ConsultorHistorico) {
	r.GET("/historico/:ticker", func(c *gin.Context) {
		rango := c.DefaultQuery("rango", string(historico.Rango1M))
		h, err := s.Consultar(c.Request.Context(), c.Param("ticker"), strings.ToUpper(rango))
		switch {
		case err == nil:
			c.JSON(http.StatusOK, historicoAJSON(h))
		case errors.Is(err, historico.ErrRangoInvalido):
			responderError(c, http.StatusBadRequest, "rango_invalido", err.Error())
		case errors.Is(err, historico.ErrSinDatos):
			responderError(c, http.StatusNotFound, "sin_historico",
				"No hay histórico para "+strings.ToUpper(c.Param("ticker"))+" en ese rango.")
		case errors.Is(err, historico.ErrProveedorNoDisponible):
			responderError(c, http.StatusServiceUnavailable, "proveedor_no_disponible", mensajeNoDisponible)
		default:
			responderErrorDominio(c, err)
		}
	})
}

// BarraJSON es una barra del gráfico.
type BarraJSON struct {
	Hora     time.Time `json:"t"`
	Apertura string    `json:"apertura"`
	Maximo   string    `json:"maximo"`
	Minimo   string    `json:"minimo"`
	Cierre   string    `json:"cierre"`
	Volumen  int64     `json:"volumen"`
}

// EstadisticasJSON resume el rango.
type EstadisticasJSON struct {
	Promedio     string    `json:"promedio"`
	Minimo       string    `json:"minimo"`
	MinimoEn     time.Time `json:"minimoEn"`
	Maximo       string    `json:"maximo"`
	MaximoEn     time.Time `json:"maximoEn"`
	Variacion    string    `json:"variacion"`
	VariacionPct string    `json:"variacionPct"`
}

// HistoricoJSON es la respuesta de GET /historico/{ticker}.
type HistoricoJSON struct {
	Ticker         string           `json:"ticker"`
	Rango          string           `json:"rango"`
	Intervalo      string           `json:"intervalo"`
	Desde          time.Time        `json:"desde"`
	Hasta          time.Time        `json:"hasta"`
	Barras         []BarraJSON      `json:"barras"`
	Estadisticas   EstadisticasJSON `json:"estadisticas"`
	Fuente         string           `json:"fuente"`
	ObtenidoEn     time.Time        `json:"obtenidoEn"`
	Desactualizado bool             `json:"desactualizado"`
}

func historicoAJSON(h historico.Historico) HistoricoJSON {
	barras := make([]BarraJSON, len(h.Barras))
	for i, b := range h.Barras {
		barras[i] = BarraJSON{
			Hora: b.Hora, Apertura: b.Apertura.StringFixed(decimales), Maximo: b.Maximo.StringFixed(decimales),
			Minimo: b.Minimo.StringFixed(decimales), Cierre: b.Cierre.StringFixed(decimales), Volumen: b.Volumen,
		}
	}
	e := h.Estadisticas
	return HistoricoJSON{
		Ticker: h.Ticker, Rango: string(h.Rango), Intervalo: string(h.Intervalo),
		Desde: h.Desde, Hasta: h.Hasta, Barras: barras,
		Estadisticas: EstadisticasJSON{
			Promedio: e.Promedio.StringFixed(decimales),
			Minimo:   e.Minimo.StringFixed(decimales), MinimoEn: e.MinimoEn,
			Maximo: e.Maximo.StringFixed(decimales), MaximoEn: e.MaximoEn,
			Variacion: e.Variacion.StringFixed(decimales), VariacionPct: e.VariacionPct.StringFixed(decimales),
		},
		Fuente: h.Fuente, ObtenidoEn: h.ObtenidoEn, Desactualizado: h.Desactualizado,
	}
}
