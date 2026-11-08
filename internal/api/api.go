// Package api expone las consultas de cotizaciones por HTTP (Gin).
// El JWT lo valida inf01 con auth_request antes de llegar aquí.
package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/cotizaciones"
)

// Decimales con que se serializan precios y porcentajes (acordado con el frontend:
// texto con 2 decimales fijos, p. ej. "227.48").
const decimales = 2

// Consultor es lo que la API necesita del dominio.
type Consultor interface {
	Consultar(ctx context.Context, tickers []string) (cotizaciones.Resultado, error)
}

// Registrar agrega las rutas de cotizaciones al router.
func Registrar(r gin.IRouter, s Consultor, opciones ...Opcion) {
	h := &manejador{s: s}
	for _, o := range opciones {
		o(h)
	}
	r.GET("/cotizaciones", h.varias)
	r.GET("/cotizaciones/:ticker", h.una)
	r.GET("/acciones/:ticker/indicadores", h.indicadores)
}

type manejador struct {
	s   Consultor
	e   ConsultorEstadisticas
	log *slog.Logger
}

// CotizacionJSON es el esquema público de una cotización (ver contratos.md).
// Las etiquetas example y description alimentan la especificación OpenAPI (docs.go);
// los ejemplos son datos ficticios.
type CotizacionJSON struct {
	Ticker         string    `json:"ticker" example:"AAPL" description:"Ticker en mayúsculas."`
	UltimoPrecio   string    `json:"ultimoPrecio" example:"227.48" description:"Precio del último trade, texto con 2 decimales."`
	PrecioEn       time.Time `json:"precioEn" example:"2026-10-30T19:59:59Z" description:"Hora del último trade (con el mercado cerrado, la del cierre)."`
	Bid            *string   `json:"bid" example:"227.45" description:"Mejor oferta de compra; null si no hay."`
	Ask            *string   `json:"ask" example:"227.52" description:"Mejor oferta de venta; null si no hay."`
	Spread         *string   `json:"spread" example:"0.07" description:"ask − bid; null si falta alguno."`
	Volumen        int64     `json:"volumen" example:"1843210" description:"Volumen del día en el feed del proveedor."`
	CierreAnterior *string   `json:"cierreAnterior" example:"225.10" description:"Cierre de la sesión anterior; null si no hay."`
	Variacion      *string   `json:"variacion" example:"2.38" description:"ultimoPrecio − cierreAnterior."`
	VariacionPct   *string   `json:"variacionPct" example:"1.06" description:"Variación en porcentaje (1.06 = 1,06 %)."`
	Capitalizacion *string   `json:"capitalizacion" description:"Capitalización en dólares enteros; null mientras no haya proveedor (HU-20 CA2)."`
	Fuente         string    `json:"fuente" example:"alpaca-iex" description:"Proveedor y feed."`
	ObtenidoEn     time.Time `json:"obtenidoEn" example:"2026-11-02T15:00:00Z" description:"Cuándo ms03 consultó al proveedor."`
	Desactualizado bool      `json:"desactualizado" example:"false" description:"true si el proveedor falló y es el último dato guardado."`
}

// IndicadoresJSON es el esquema de /acciones/{ticker}/indicadores.
type IndicadoresJSON struct {
	Ticker         string    `json:"ticker" example:"MSFT"`
	Volumen        int64     `json:"volumen" example:"912034"`
	Variacion      *string   `json:"variacion" example:"-2.65"`
	VariacionPct   *string   `json:"variacionPct" example:"-0.61"`
	Capitalizacion *string   `json:"capitalizacion"`
	ObtenidoEn     time.Time `json:"obtenidoEn" example:"2026-11-02T15:00:00Z"`
	Desactualizado bool      `json:"desactualizado" example:"false"`
	// Estadisticas de la serie diaria en la ventana pedida (S5-09); null si no hay barras.
	Estadisticas *EstadisticasSerieJSON `json:"estadisticas" description:"Estadísticas de la serie diaria guardada en db03 para la ventana pedida; null si no hay barras o el proveedor no responde y no hay nada guardado."`
}

// LoteJSON es la respuesta de GET /cotizaciones?tickers=.
type LoteJSON struct {
	Cotizaciones  []CotizacionJSON `json:"cotizaciones" description:"En el orden pedido, frescas o desactualizadas."`
	NoEncontrados []string         `json:"noEncontrados" example:"[\"ZZZZ\"]" description:"El proveedor respondió pero no conoce el ticker."`
	NoDisponibles []string         `json:"noDisponibles" example:"[]" description:"El proveedor falló y el ticker nunca se había guardado."`
}

// ErrorJSON es el cuerpo de los errores.
type ErrorJSON struct {
	Error   string `json:"error" example:"ticker_invalido" description:"Código estable del error."`
	Mensaje string `json:"mensaje" example:"tickers inválidos (solo letras, de 1 a 5): BRK1"`
}

// NoDisponibleJSON es el 503 de GET /cotizaciones?tickers=: además del error,
// los tickers que no tienen ningún dato guardado.
type NoDisponibleJSON struct {
	Error         string   `json:"error" example:"proveedor_no_disponible"`
	Mensaje       string   `json:"mensaje" example:"El proveedor de datos de mercado no responde…"`
	NoDisponibles []string `json:"noDisponibles" example:"[\"AAPL\"]"`
}

func (h *manejador) varias(c *gin.Context) {
	param := c.Query("tickers")
	if strings.TrimSpace(param) == "" {
		responderError(c, http.StatusBadRequest, "tickers_requeridos", "Indique los tickers, p. ej. ?tickers=AAPL,MSFT.")
		return
	}
	res, err := h.s.Consultar(c.Request.Context(), strings.Split(param, ","))
	lote := LoteJSON{
		Cotizaciones:  make([]CotizacionJSON, 0, len(res.Cotizaciones)),
		NoEncontrados: vacioSiNil(res.NoEncontrados),
		NoDisponibles: vacioSiNil(res.NoDisponibles),
	}
	for _, q := range res.Cotizaciones {
		lote.Cotizaciones = append(lote.Cotizaciones, aJSON(q))
	}
	if errors.Is(err, cotizaciones.ErrProveedorNoDisponible) {
		c.JSON(http.StatusServiceUnavailable, NoDisponibleJSON{
			Error: "proveedor_no_disponible", Mensaje: mensajeNoDisponible, NoDisponibles: lote.NoDisponibles,
		})
		return
	}
	if err != nil {
		responderErrorDominio(c, err)
		return
	}
	c.JSON(http.StatusOK, lote)
}

func (h *manejador) una(c *gin.Context) {
	q, ok := h.consultarUna(c)
	if ok {
		c.JSON(http.StatusOK, aJSON(q))
	}
}

func (h *manejador) indicadores(c *gin.Context) {
	q, ok := h.consultarUna(c)
	if !ok {
		return
	}
	est, ok := h.estadisticasDe(c, q.Ticker)
	if !ok {
		return
	}
	j := aJSON(q)
	c.JSON(http.StatusOK, IndicadoresJSON{
		Ticker: j.Ticker, Volumen: j.Volumen, Variacion: j.Variacion, VariacionPct: j.VariacionPct,
		Capitalizacion: j.Capitalizacion, ObtenidoEn: j.ObtenidoEn, Desactualizado: j.Desactualizado,
		Estadisticas: est,
	})
}

const mensajeNoDisponible = "El proveedor de datos de mercado no responde y todavía no hay una cotización guardada. Intente de nuevo en unos segundos."

// consultarUna resuelve /…/:ticker y responde el error si lo hay.
func (h *manejador) consultarUna(c *gin.Context) (cotizaciones.Cotizacion, bool) {
	ticker := c.Param("ticker")
	res, err := h.s.Consultar(c.Request.Context(), []string{ticker})
	switch {
	case errors.Is(err, cotizaciones.ErrProveedorNoDisponible):
		responderError(c, http.StatusServiceUnavailable, "proveedor_no_disponible", mensajeNoDisponible)
	case err != nil:
		responderErrorDominio(c, err)
	case len(res.Cotizaciones) == 0:
		responderError(c, http.StatusNotFound, "ticker_no_encontrado",
			"No hay cotización para "+strings.ToUpper(ticker)+".")
	default:
		return res.Cotizaciones[0], true
	}
	return cotizaciones.Cotizacion{}, false
}

func responderErrorDominio(c *gin.Context, err error) {
	var invalidos *cotizaciones.TickersInvalidosError
	switch {
	case errors.As(err, &invalidos):
		responderError(c, http.StatusBadRequest, "ticker_invalido", err.Error())
	case errors.Is(err, cotizaciones.ErrSinTickers):
		responderError(c, http.StatusBadRequest, "tickers_requeridos", err.Error())
	case errors.Is(err, cotizaciones.ErrDemasiadosTickers):
		responderError(c, http.StatusBadRequest, "demasiados_tickers", err.Error())
	default:
		_ = c.Error(err)
		responderError(c, http.StatusInternalServerError, "error_interno", "Error inesperado al consultar cotizaciones.")
	}
}

func responderError(c *gin.Context, estado int, codigo, mensaje string) {
	c.JSON(estado, ErrorJSON{Error: codigo, Mensaje: mensaje})
}

func aJSON(q cotizaciones.Cotizacion) CotizacionJSON {
	return CotizacionJSON{
		Ticker:         q.Ticker,
		UltimoPrecio:   q.UltimoPrecio.StringFixed(decimales),
		PrecioEn:       q.PrecioEn,
		Bid:            positivo(q.Bid),
		Ask:            positivo(q.Ask),
		Spread:         texto(q.Spread),
		Volumen:        q.Volumen,
		CierreAnterior: texto(q.CierreAnterior),
		Variacion:      texto(q.Variacion),
		VariacionPct:   texto(q.VariacionPct),
		Capitalizacion: textoEntero(q.Capitalizacion),
		Fuente:         q.Fuente,
		ObtenidoEn:     q.ObtenidoEn,
		Desactualizado: q.Desactualizado,
	}
}

func texto(d decimal.NullDecimal) *string {
	if !d.Valid {
		return nil
	}
	s := d.Decimal.StringFixed(decimales)
	return &s
}

// textoEntero: la capitalización va en dólares enteros.
func textoEntero(d decimal.NullDecimal) *string {
	if !d.Valid {
		return nil
	}
	s := d.Decimal.StringFixed(0)
	return &s
}

// positivo: un bid o ask en cero significa que no hay oferta → null.
func positivo(d decimal.Decimal) *string {
	if !d.IsPositive() {
		return nil
	}
	s := d.StringFixed(decimales)
	return &s
}

func vacioSiNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
