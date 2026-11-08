// Package falso es un proveedor de cotizaciones en memoria para las pruebas y
// para correr ms03 en local sin llaves de Alpaca (PROVEEDOR_COTIZACIONES=falso).
package falso

import (
	"context"
	"sync"
	"time"

	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/cotizaciones"
)

// Proveedor devuelve las cotizaciones que tenga cargadas y cuenta las llamadas.
type Proveedor struct {
	mu      sync.Mutex
	datos   map[string]cotizaciones.Cotizacion
	err     error
	espera  time.Duration
	llamado [][]string

	llamadasBarras int

	intervaloStream time.Duration
}

// Nuevo crea un proveedor con las cotizaciones dadas.
func Nuevo(lista ...cotizaciones.Cotizacion) *Proveedor {
	p := &Proveedor{datos: map[string]cotizaciones.Cotizacion{}}
	for _, c := range lista {
		p.datos[c.Ticker] = c
	}
	return p
}

// ConDatosDeEjemplo carga algunas acciones de NYSE y NASDAQ con precios fijos.
func ConDatosDeEjemplo() *Proveedor {
	hora := time.Date(2026, 10, 30, 19, 59, 59, 0, time.UTC)
	nueva := func(t, precio, bid, ask, cierre string, volumen int64) cotizaciones.Cotizacion {
		return cotizaciones.Cotizacion{
			Ticker: t, UltimoPrecio: decimal.RequireFromString(precio), PrecioEn: hora,
			Bid: decimal.RequireFromString(bid), Ask: decimal.RequireFromString(ask),
			Volumen: volumen, CierreAnterior: decimal.NewNullDecimal(decimal.RequireFromString(cierre)),
			Fuente: "falso",
		}
	}
	return Nuevo(
		nueva("AAPL", "227.48", "227.45", "227.52", "225.10", 1843210),
		nueva("MSFT", "431.15", "431.10", "431.22", "433.80", 912034),
		nueva("GOOGL", "171.02", "170.98", "171.05", "169.44", 1205377),
		nueva("AMZN", "190.75", "190.70", "190.80", "191.30", 2210544),
		nueva("TSLA", "249.90", "249.85", "250.01", "238.20", 4021876),
		nueva("KO", "68.31", "68.30", "68.33", "68.31", 503112),
	)
}

// FallarCon hace que las llamadas siguientes devuelvan err (nil para dejar de fallar).
func (p *Proveedor) FallarCon(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.err = err
}

// Demorar hace que cada llamada espere d o hasta que se cancele el contexto.
func (p *Proveedor) Demorar(d time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.espera = d
}

// Fijar agrega o reemplaza una cotización.
func (p *Proveedor) Fijar(c cotizaciones.Cotizacion) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.datos[c.Ticker] = c
}

// Llamadas devuelve los lotes pedidos, en orden.
func (p *Proveedor) Llamadas() [][]string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([][]string(nil), p.llamado...)
}

// Cotizaciones implementa cotizaciones.ProveedorCotizaciones.
func (p *Proveedor) Cotizaciones(ctx context.Context, tickers []string) ([]cotizaciones.Cotizacion, error) {
	p.mu.Lock()
	p.llamado = append(p.llamado, append([]string(nil), tickers...))
	espera, err := p.espera, p.err
	p.mu.Unlock()

	if espera > 0 {
		select {
		case <-time.After(espera):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if err != nil {
		return nil, err
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	salida := make([]cotizaciones.Cotizacion, 0, len(tickers))
	for _, t := range tickers {
		if c, ok := p.datos[t]; ok {
			salida = append(salida, c)
		}
	}
	return salida, nil
}
