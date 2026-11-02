// Package alpaca es el adaptador de ext02 Alpaca Market Data para el puerto
// cotizaciones.ProveedorCotizaciones. Traduce los snapshots de Alpaca al
// modelo interno; el formato de Alpaca no sale de este paquete.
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

// ErrSinCredenciales: faltan las llaves de Alpaca en la configuración.
var ErrSinCredenciales = errors.New("alpaca: faltan ALPACA_API_KEY_ID y ALPACA_API_SECRET_KEY")

// Config del adaptador.
type Config struct {
	URLBase   string
	KeyID     string
	SecretKey string
	// Feed: "iex" en el plan gratuito (una sola bolsa), "sip" con suscripción.
	Feed string
	// AutenticacionBasica usa HTTP Basic en lugar de las cabeceras APCA-*
	// (necesario si se usan llaves de Broker API).
	AutenticacionBasica bool
	// Cliente HTTP; el timeout real lo pone el contexto del servicio.
	Cliente *http.Client
}

// Proveedor consulta GET /v2/stocks/snapshots?symbols=A,B,C.
type Proveedor struct {
	cfg Config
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
	return &Proveedor{cfg: cfg}
}

// Formato de Alpaca (solo los campos que se usan).
type snapshot struct {
	LatestTrade  *trade `json:"latestTrade"`
	LatestQuote  *quote `json:"latestQuote"`
	DailyBar     *barra `json:"dailyBar"`
	PrevDailyBar *barra `json:"prevDailyBar"`
}

type trade struct {
	Precio decimal.Decimal `json:"p"`
	Hora   time.Time       `json:"t"`
}

type quote struct {
	Bid decimal.Decimal `json:"bp"`
	Ask decimal.Decimal `json:"ap"`
}

type barra struct {
	Cierre  decimal.Decimal `json:"c"`
	Volumen decimal.Decimal `json:"v"`
}

// Cotizaciones hace una sola petición para todo el lote.
func (p *Proveedor) Cotizaciones(ctx context.Context, tickers []string) ([]cotizaciones.Cotizacion, error) {
	if p.cfg.KeyID == "" || p.cfg.SecretKey == "" {
		return nil, ErrSinCredenciales
	}
	consulta := url.Values{}
	consulta.Set("symbols", strings.Join(tickers, ","))
	consulta.Set("feed", p.cfg.Feed)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		p.cfg.URLBase+"/v2/stocks/snapshots?"+consulta.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("alpaca: armar petición: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if p.cfg.AutenticacionBasica {
		req.SetBasicAuth(p.cfg.KeyID, p.cfg.SecretKey)
	} else {
		req.Header.Set("APCA-API-KEY-ID", p.cfg.KeyID)
		req.Header.Set("APCA-API-SECRET-KEY", p.cfg.SecretKey)
	}

	resp, err := p.cfg.Cliente.Do(req)
	if err != nil {
		return nil, fmt.Errorf("alpaca: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		cuerpo, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return nil, fmt.Errorf("alpaca: respondió %d: %s", resp.StatusCode, strings.TrimSpace(string(cuerpo)))
	}

	var snapshots map[string]*snapshot
	if err := json.NewDecoder(resp.Body).Decode(&snapshots); err != nil {
		return nil, fmt.Errorf("alpaca: respuesta ilegible: %w", err)
	}

	fuente := "alpaca-" + p.cfg.Feed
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
