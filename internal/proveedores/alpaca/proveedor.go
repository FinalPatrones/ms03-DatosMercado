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

const (
	// URLPorDefecto es la API de datos de mercado de Alpaca.
	URLPorDefecto = "https://data.alpaca.markets"
	// URLAuthPorDefecto es el servidor de tokens OAuth2 de Alpaca.
	URLAuthPorDefecto = "https://authx.alpaca.markets"
)

// ErrSinCredenciales: faltan las credenciales de Alpaca en la configuración.
var ErrSinCredenciales = errors.New("alpaca: faltan ALPACA_CLIENT_ID y ALPACA_CLIENT_SECRET (o ALPACA_API_KEY_ID y ALPACA_API_SECRET_KEY)")

// Config del adaptador.
type Config struct {
	URLBase string
	// OAuth2 client credentials (llaves de Broker API, las de ms05). Tienen prioridad.
	URLAuth      string
	ClientID     string
	ClientSecret string
	// Llaves de Trading API (cabeceras APCA-*), alternativa a OAuth2.
	KeyID     string
	SecretKey string
	// Feed: "iex" en el plan gratuito (una sola bolsa), "sip" con suscripción.
	Feed string
	// Cliente HTTP; el timeout real lo pone el contexto del servicio.
	Cliente *http.Client
}

// ModoAutenticacion indica qué credenciales se usarán: "oauth2", "llaves" o "ninguna".
func (c Config) ModoAutenticacion() string {
	switch {
	case c.ClientID != "" && c.ClientSecret != "":
		return "oauth2"
	case c.KeyID != "" && c.SecretKey != "":
		return "llaves"
	default:
		return "ninguna"
	}
}

// Proveedor consulta la API de datos de mercado de Alpaca.
type Proveedor struct {
	cfg   Config
	token *tokenOAuth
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
	if cfg.Cliente == nil {
		cfg.Cliente = &http.Client{Timeout: 5 * time.Second}
	}
	p := &Proveedor{cfg: cfg}
	if cfg.ModoAutenticacion() == "oauth2" {
		if cfg.URLAuth == "" {
			cfg.URLAuth = URLAuthPorDefecto
		}
		p.token = &tokenOAuth{
			url: urlToken(cfg.URLAuth), id: cfg.ClientID, secreto: cfg.ClientSecret,
			cliente: cfg.Cliente, ahora: time.Now,
		}
	}
	return p
}

// Calentar pide el token OAuth2 por adelantado, para que la primera consulta no
// pague la conexión con el servidor de tokens. Sin OAuth2 no hace nada.
func (p *Proveedor) Calentar(ctx context.Context) error {
	if p.token == nil {
		return nil
	}
	_, err := p.token.obtener(ctx, false)
	return err
}

// get hace un GET autenticado a la API de datos y decodifica el JSON en destino.
// Con OAuth2, ante un 401 renueva el token una sola vez y reintenta.
func (p *Proveedor) get(ctx context.Context, ruta string, consulta url.Values, destino any) error {
	if p.cfg.ModoAutenticacion() == "ninguna" {
		return ErrSinCredenciales
	}
	resp, err := p.hacer(ctx, ruta, consulta, false)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized && p.token != nil {
		_ = resp.Body.Close()
		if resp, err = p.hacer(ctx, ruta, consulta, true); err != nil {
			return err
		}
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

func (p *Proveedor) hacer(ctx context.Context, ruta string, consulta url.Values, forzarToken bool) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.cfg.URLBase+ruta+"?"+consulta.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("alpaca: armar petición: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if p.token != nil {
		token, err := p.token.obtener(ctx, forzarToken)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
	} else {
		req.Header.Set("APCA-API-KEY-ID", p.cfg.KeyID)
		req.Header.Set("APCA-API-SECRET-KEY", p.cfg.SecretKey)
	}
	resp, err := p.cfg.Cliente.Do(req)
	if err != nil {
		return nil, fmt.Errorf("alpaca: %w", err)
	}
	return resp, nil
}

// Formato de los snapshots de Alpaca (solo los campos que se usan).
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

func (p *Proveedor) fuente() string { return "alpaca-" + p.cfg.Feed }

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
