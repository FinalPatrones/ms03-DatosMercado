package api

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/swaggest/openapi-go"
	"github.com/swaggest/openapi-go/openapi3"
	"github.com/swaggest/swgui"
	"github.com/swaggest/swgui/v5emb"
)

// Documentación OpenAPI 3 de ms03 (repositorios/CLAUDE.md §10): la especificación
// se genera desde los DTO de api.go y se sirve en GET /docs/openapi.json, con
// Swagger UI en GET /docs/. Detrás de inf01 se publica como /ms03/docs/ con la
// cabecera X-Forwarded-Prefix: /ms03.

const esquemaJWT = "jwt"

// Peticiones, solo para describir los parámetros en la especificación.
type peticionLote struct {
	Tickers string `query:"tickers" required:"true" example:"AAPL,MSFT" pattern:"^[A-Za-z,]+$" description:"Tickers separados por coma (solo letras, de 1 a 5; máximo 50)."`
}

type peticionTicker struct {
	Ticker string `path:"ticker" example:"AAPL" pattern:"^[A-Za-z]{1,5}$" description:"Ticker (solo letras, de 1 a 5)."`
}

type peticionIndicadores struct {
	Ticker  string `path:"ticker" example:"AAPL" pattern:"^[A-Za-z]{1,5}$" description:"Ticker (solo letras, de 1 a 5)."`
	Ventana string `query:"ventana" enum:"1M,3M,6M,1A" default:"3M" description:"Sesiones de las estadísticas: 1M = 21, 3M = 63, 6M = 126, 1A = 252."`
}

type peticionHistorico struct {
	Ticker string `path:"ticker" example:"AAPL" pattern:"^[A-Za-z]{1,5}$" description:"Ticker (solo letras, de 1 a 5)."`
	Rango  string `query:"rango" enum:"1D,1S,1M,3M,1A" default:"1M" description:"1D: última sesión en barras de 5 min · 1S: 7 días en barras de 1 h · 1M, 3M y 1A: barras diarias."`
}

type respuestaDoc struct {
	estado      int
	cuerpo      any
	descripcion string
}

type operacionDoc struct {
	metodo, ruta, resumen, descripcion string
	// etiqueta agrupa la operación en Swagger UI; vacía es "Cotizaciones".
	etiqueta   string
	peticion   any
	respuestas []respuestaDoc
}

var (
	errorTicker       = respuestaDoc{http.StatusBadRequest, new(ErrorJSON), "Ticker con formato inválido (`ticker_invalido`)."}
	errorNoEncontrado = respuestaDoc{http.StatusNotFound, new(ErrorJSON), "El proveedor no conoce el ticker (`ticker_no_encontrado`)."}
	errorProveedor    = respuestaDoc{http.StatusServiceUnavailable, new(ErrorJSON),
		"El proveedor no responde y no hay dato guardado (`proveedor_no_disponible`)."}
)

// operaciones documenta cada ruta de Registrar. TestEspecificacionCubreLasRutas
// falla si se agrega una ruta sin documentarla.
var operaciones = []operacionDoc{
	{
		metodo: http.MethodGet, ruta: "/cotizaciones",
		resumen: "Cotizaciones de varias acciones",
		descripcion: "La usa el dashboard. Los datos con menos de 10 s salen de la caché (db04); los que faltan o vencieron " +
			"se piden al proveedor en una sola llamada. Un ticker desconocido no tumba el lote: va a `noEncontrados`.",
		peticion: new(peticionLote),
		respuestas: []respuestaDoc{
			{http.StatusOK, new(LoteJSON), "Hay al menos una cotización, o el proveedor respondió."},
			{http.StatusBadRequest, new(ErrorJSON), "Sin `tickers`, formato inválido o más de 50."},
			{http.StatusServiceUnavailable, new(NoDisponibleJSON), "El proveedor no responde y ningún ticker pedido tiene dato guardado."},
		},
	},
	{
		metodo: http.MethodGet, ruta: "/cotizaciones/{ticker}",
		resumen:     "Cotización de una acción",
		descripcion: "Último precio, ofertas, volumen y variación del día. Si el proveedor falla, el último dato guardado con `desactualizado: true`.",
		peticion:    new(peticionTicker),
		respuestas: []respuestaDoc{
			{http.StatusOK, new(CotizacionJSON), "Cotización."},
			errorTicker, errorNoEncontrado, errorProveedor,
		},
	},
	{
		metodo: http.MethodGet, ruta: "/acciones/{ticker}/indicadores",
		resumen: "Indicadores y estadísticas de una acción",
		descripcion: "Volumen, variación y capitalización (hoy `null`), con las reglas de caché de la cotización, y `estadisticas` de la " +
			"serie diaria guardada en db03 (`mdb_mercado.barras_diarias`) para la ventana: media, varianza, desviación, volatilidad " +
			"diaria y anual, medias móviles de 20, 50 y 200, entropía y comportamiento medio. La serie se actualiza de forma " +
			"incremental a lo sumo cada hora. Fórmulas en el paquete `internal/estadisticas`.",
		peticion: new(peticionIndicadores),
		respuestas: []respuestaDoc{
			{http.StatusOK, new(IndicadoresJSON), "Indicadores."},
			{http.StatusBadRequest, new(ErrorJSON), "Ticker (`ticker_invalido`) o ventana (`ventana_invalida`) inválidos."},
			errorNoEncontrado, errorProveedor,
		},
	},
	{
		metodo: http.MethodGet, ruta: "/historico/{ticker}", etiqueta: "Histórico",
		resumen: "Histórico de precios con promedio, mínimo y máximo",
		descripcion: "Barras OHLCV del rango para el gráfico del detalle de la acción (UI-INV-03). Las intradía solo incluyen " +
			"la sesión regular (9:30–16:00 en Nueva York). `promedio` es la media de los cierres; `minimo` y `maximo`, el precio más " +
			"bajo y más alto negociados. Caché `hist:{ticker}:{rango}`; si el proveedor falla, el último guardado con `desactualizado: true`.",
		peticion: new(peticionHistorico),
		respuestas: []respuestaDoc{
			{http.StatusOK, new(HistoricoJSON), "Histórico."},
			{http.StatusBadRequest, new(ErrorJSON), "Rango (`rango_invalido`) o ticker (`ticker_invalido`) inválido."},
			{http.StatusNotFound, new(ErrorJSON), "No hay barras para el ticker en ese rango (`sin_historico`)."},
			errorProveedor,
		},
	},
}

// Especificacion genera el JSON OpenAPI 3 de ms03.
func Especificacion() ([]byte, error) {
	r := openapi3.NewReflector()
	r.Spec.Info.
		WithTitle("ms03 · Datos de Mercado").
		WithVersion("1.0.0").
		WithDescription("Cotizaciones de Acciones UD con caché en db04. Precios de ext02 Alpaca Market Data " +
			"(feed IEX: una sola bolsa, no el consolidado SIP). Montos como texto con 2 decimales.")
	r.Spec.WithServers(
		openapi3.Server{URL: "/api", Description: descripcionServidor("A través de inf01 (Nginx), con el JWT de ms01.")},
		openapi3.Server{URL: "/", Description: descripcionServidor("Directo al servicio (solo red backend).")},
	)
	r.Spec.SetHTTPBearerTokenSecurity(esquemaJWT, "JWT",
		"Access token emitido por ms01. Lo valida inf01 con auth_request antes de llegar a ms03.")

	for _, op := range operaciones {
		oc, err := r.NewOperationContext(op.metodo, op.ruta)
		if err != nil {
			return nil, fmt.Errorf("openapi %s %s: %w", op.metodo, op.ruta, err)
		}
		etiqueta := op.etiqueta
		if etiqueta == "" {
			etiqueta = "Cotizaciones"
		}
		oc.SetTags(etiqueta)
		oc.SetSummary(op.resumen)
		oc.SetDescription(op.descripcion)
		oc.AddSecurity(esquemaJWT)
		oc.AddReqStructure(op.peticion)
		for _, resp := range op.respuestas {
			oc.AddRespStructure(resp.cuerpo, func(cu *openapi.ContentUnit) {
				cu.HTTPStatus = resp.estado
				cu.Description = resp.descripcion
			})
		}
		if err := r.AddOperation(oc); err != nil {
			return nil, fmt.Errorf("openapi %s %s: %w", op.metodo, op.ruta, err)
		}
	}
	return r.Spec.MarshalJSON()
}

func descripcionServidor(s string) *string { return &s }

// prefijoValido: X-Forwarded-Prefix solo puede ser una ruta simple (p. ej. /ms03).
var prefijoValido = regexp.MustCompile(`^(/[A-Za-z0-9._-]+)*$`)

// maxPrefijos limita los Swagger UI guardados por prefijo.
const maxPrefijos = 8

// swaggerUI sirve Swagger UI (recursos embebidos, sin CDN) armando sus enlaces
// con X-Forwarded-Prefix, para que funcione en /docs/ y en /ms03/docs/.
type swaggerUI struct {
	mu         sync.Mutex
	porPrefijo map[string]http.Handler
}

func (s *swaggerUI) para(prefijo string) http.Handler {
	s.mu.Lock()
	defer s.mu.Unlock()
	if h, ok := s.porPrefijo[prefijo]; ok {
		return h
	}
	h := v5emb.NewHandlerWithConfig(swgui.Config{
		Title:            "ms03 · Datos de Mercado",
		SwaggerJSON:      prefijo + "/docs/openapi.json",
		BasePath:         prefijo + "/docs/",
		InternalBasePath: "/docs/",
	})
	if len(s.porPrefijo) < maxPrefijos {
		s.porPrefijo[prefijo] = h
	}
	return h
}

// RegistrarDocs agrega GET /docs/openapi.json y Swagger UI en /docs/.
func RegistrarDocs(r gin.IRouter) error {
	spec, err := Especificacion()
	if err != nil {
		return err
	}
	ui := &swaggerUI{porPrefijo: map[string]http.Handler{}}
	// GET /docs lo redirige Gin a /docs/ (RedirectTrailingSlash). Detrás de inf01
	// no aplica: solo se reenvía /ms03/docs/, con la barra.
	r.GET("/docs/*archivo", func(c *gin.Context) {
		if c.Param("archivo") == "/openapi.json" {
			c.Data(http.StatusOK, "application/json", spec)
			return
		}
		prefijo := strings.TrimRight(c.GetHeader("X-Forwarded-Prefix"), "/")
		if !prefijoValido.MatchString(prefijo) {
			prefijo = ""
		}
		ui.para(prefijo).ServeHTTP(c.Writer, c.Request)
	})
	return nil
}
