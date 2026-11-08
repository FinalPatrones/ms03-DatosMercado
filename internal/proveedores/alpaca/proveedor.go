// Package alpaca es el adaptador de ext02 Alpaca Market Data para los puertos
// cotizaciones.ProveedorCotizaciones e historico.ProveedorHistorico. Traduce
// los snapshots y las barras de Alpaca al modelo interno; el formato de Alpaca
// no sale de este paquete.
package alpaca

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/cotizaciones"
)

// URLPorDefecto es la API de datos de mercado de Alpaca.
const URLPorDefecto = "https://data.alpaca.markets"

// ErrSinCredenciales: faltan las credenciales de Alpaca en la configuración.
var ErrSinCredenciales = errors.New(
	"alpaca: faltan ALPACA_CLIENT_ID y ALPACA_CLIENT_SECRET (o ALPACA_API_KEY_ID y ALPACA_API_SECRET_KEY)")

// Config del adaptador. Hay dos formas de autenticarse:
//
//   - OAuth2 client credentials (ClientID y ClientSecret): credenciales de la
//     Broker API, las mismas de ms05. Es la que se usa en Acciones UD: con ellas
//     Basic y las cabeceras APCA-* responden 401.
//   - Llaves de la Trading API (KeyID y SecretKey) en las cabeceras APCA-*, o en
//     HTTP Basic con AutenticacionBasica.
//
// Si están ClientID y ClientSecret, se usa OAuth2.
type Config struct {
	URLBase string
	// URLAuth es el servidor de tokens OAuth2; debe ser del mismo entorno que
	// URLBase (sandbox con sandbox).
	URLAuth      string
	ClientID     string
	ClientSecret string
	KeyID        string
	SecretKey    string
	// Feed: "iex" en el plan gratuito (una sola bolsa), "sip" con suscripción.
	Feed string
	// URLStream es el streaming (wss://…); vacío → el del mismo entorno que URLBase.
	URLStream string
	// FeedStream es el feed del streaming; vacío → Feed. "test" da datos de
	// prueba (símbolo FAKEPACA) a toda hora, útil con el mercado cerrado.
	FeedStream string
	// AutenticacionBasica usa HTTP Basic en lugar de las cabeceras APCA-*
	// (necesario si se usan llaves de Broker API).
	AutenticacionBasica bool
	// Cliente HTTP; el timeout real lo pone el contexto del servicio.
	Cliente *http.Client
}

// Proveedor consulta los snapshots y las barras de la API de datos de Alpaca.
type Proveedor struct {
	cfg   Config
	token *fuenteToken // nil si no se usa OAuth2
}

// Nuevo crea el adaptador completando los valores por defecto.
func Nuevo(cfg Config) *Proveedor {
	if cfg.URLBase == "" {
		cfg.URLBase = URLPorDefecto
	}
	cfg.URLBase = strings.TrimRight(cfg.URLBase, "/")
	if cfg.Feed == "" {
		cfg.Feed = "iex"
	}
	if cfg.URLStream == "" {
		cfg.URLStream = URLStreamPara(cfg.URLBase)
	}
	cfg.URLStream = strings.TrimRight(cfg.URLStream, "/")
	if cfg.FeedStream == "" {
		cfg.FeedStream = cfg.Feed
	}
	if cfg.Cliente == nil {
		cfg.Cliente = &http.Client{Timeout: 5 * time.Second}
	}
	if cfg.URLAuth == "" {
		cfg.URLAuth = URLAuthPorDefecto
	}
	p := &Proveedor{cfg: cfg}
	if cfg.ClientID != "" && cfg.ClientSecret != "" {
		p.token = &fuenteToken{
			url: strings.TrimRight(cfg.URLAuth, "/"), clientID: cfg.ClientID, clientSecret: cfg.ClientSecret,
			cliente: cfg.Cliente, ahora: time.Now,
		}
	}
	return p
}

// Autenticacion dice qué método usará el adaptador: "oauth2", "basica",
// "cabeceras" o "ninguna" (faltan credenciales).
func (p *Proveedor) Autenticacion() string {
	switch {
	case p.token != nil:
		return "oauth2"
	case p.cfg.KeyID == "" || p.cfg.SecretKey == "":
		return "ninguna"
	case p.cfg.AutenticacionBasica:
		return "basica"
	default:
		return "cabeceras"
	}
}

// Formato de Alpaca (solo los campos que se usan).
type snapshot struct {
	LatestTrade  *trade         `json:"latestTrade"`
	LatestQuote  *quote         `json:"latestQuote"`
	DailyBar     *barraSnapshot `json:"dailyBar"`
	PrevDailyBar *barraSnapshot `json:"prevDailyBar"`
}

type trade struct {
	Precio decimal.Decimal `json:"p"`
	Hora   time.Time       `json:"t"`
}

type quote struct {
	Bid decimal.Decimal `json:"bp"`
	Ask decimal.Decimal `json:"ap"`
}

type barraSnapshot struct {
	Cierre  decimal.Decimal `json:"c"`
	Volumen decimal.Decimal `json:"v"`
}

// Calentar pide el token OAuth2 por adelantado, para que la primera consulta no
// pague la conexión con el servidor de tokens. Sin OAuth2 no hace nada.
func (p *Proveedor) Calentar(ctx context.Context) error {
	if p.token == nil {
		return nil
	}
	_, err := p.token.obtener(ctx)
	return err
}

// get hace un GET autenticado a la API de datos y decodifica el JSON en destino.
func (p *Proveedor) get(ctx context.Context, ruta string, consulta url.Values, destino any) error {
	if p.Autenticacion() == "ninguna" {
		return ErrSinCredenciales
	}
	direccion := p.cfg.URLBase + ruta + "?" + consulta.Encode()

	resp, err := p.pedir(ctx, direccion)
	if err == nil && resp.StatusCode == http.StatusUnauthorized && p.token != nil {
		// El token pudo revocarse o vencer antes de lo anunciado: se pide uno nuevo una vez.
		_ = resp.Body.Close()
		p.token.invalidar()
		resp, err = p.pedir(ctx, direccion)
	}
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		cuerpo, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("alpaca: respondió %d: %s", resp.StatusCode, strings.TrimSpace(string(cuerpo)))
	}
	if err := json.NewDecoder(resp.Body).Decode(destino); err != nil {
		return fmt.Errorf("alpaca: respuesta ilegible: %w", err)
	}
	return nil
}

func (p *Proveedor) fuente() string { return "alpaca-" + p.cfg.Feed }

// Cotizaciones hace una sola petición (GET /v2/stocks/snapshots) para todo el lote.
func (p *Proveedor) Cotizaciones(ctx context.Context, tickers []string) ([]cotizaciones.Cotizacion, error) {
	consulta := url.Values{}
	consulta.Set("symbols", strings.Join(tickers, ","))
	consulta.Set("feed", p.cfg.Feed)
	var snapshots map[string]*snapshot
	if err := p.get(ctx, "/v2/stocks/snapshots", consulta, &snapshots); err != nil {
		return nil, err
	}

	fuente := p.fuente()
	salida := make([]cotizaciones.Cotizacion, 0, len(snapshots))
	for _, t := range tickers {
		s := snapshots[t]
		if s == nil || s.LatestTrade == nil {
			continue // ticker desconocido o sin operaciones en este feed
		}
		salida = append(salida, traducir(t, s, fuente))
	}
	return salida, nil
}

// pedir hace el GET autenticado según la configuración.
func (p *Proveedor) pedir(ctx context.Context, direccion string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, direccion, nil)
	if err != nil {
		return nil, fmt.Errorf("alpaca: armar petición: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	switch p.Autenticacion() {
	case "oauth2":
		token, err := p.token.obtener(ctx)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
	case "basica":
		req.SetBasicAuth(p.cfg.KeyID, p.cfg.SecretKey)
	default:
		req.Header.Set("APCA-API-KEY-ID", p.cfg.KeyID)
		req.Header.Set("APCA-API-SECRET-KEY", p.cfg.SecretKey)
	}
	resp, err := p.cfg.Cliente.Do(req)
	if err != nil {
		return nil, fmt.Errorf("alpaca: %w", err)
	}
	return resp, nil
}

// traducir es la capa anticorrupción: snapshot de Alpaca → Cotizacion.
func traducir(ticker string, s *snapshot, fuente string) cotizaciones.Cotizacion {
	c := cotizaciones.Cotizacion{
		Ticker:       ticker,
		UltimoPrecio: s.LatestTrade.Precio,
		PrecioEn:     s.LatestTrade.Hora,
		Fuente:       fuente,
	}
	if s.LatestQuote != nil {
		c.Bid = s.LatestQuote.Bid
		c.Ask = s.LatestQuote.Ask
	}
	if s.DailyBar != nil {
		c.Volumen = s.DailyBar.Volumen.IntPart()
	}
	if s.PrevDailyBar != nil {
		c.CierreAnterior = decimal.NewNullDecimal(s.PrevDailyBar.Cierre)
	}
	return c
}
