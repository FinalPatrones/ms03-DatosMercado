// Package cotizaciones es el dominio de ms03: el modelo interno de cotización,
// los puertos hacia el proveedor y la caché, y el servicio que los combina.
// No conoce a Alpaca ni a Redis (arquitectura hexagonal).
package cotizaciones

import (
	"time"

	"github.com/shopspring/decimal"
)

// Cotizacion es el modelo interno y estable de una cotización. Es la capa
// anticorrupción: cualquier proveedor se traduce a esta forma.
//
// Los montos usan decimal.Decimal (nunca float64). Se guardan en la caché con
// toda su precisión; el redondeo para mostrar lo hace la capa HTTP.
type Cotizacion struct {
	Ticker       string          `json:"ticker"`
	UltimoPrecio decimal.Decimal `json:"ultimoPrecio"`
	// PrecioEn es la hora del último trade. Con el mercado cerrado es la del cierre.
	PrecioEn time.Time `json:"precioEn"`
	// Bid y Ask valen cero cuando el proveedor no tiene oferta (p. ej. fuera de horario en IEX).
	Bid            decimal.Decimal     `json:"bid"`
	Ask            decimal.Decimal     `json:"ask"`
	Spread         decimal.NullDecimal `json:"spread"`
	Volumen        int64               `json:"volumen"`
	CierreAnterior decimal.NullDecimal `json:"cierreAnterior"`
	Variacion      decimal.NullDecimal `json:"variacion"`
	VariacionPct   decimal.NullDecimal `json:"variacionPct"`
	// Capitalizacion queda vacía en el Sprint 3: Alpaca no la entrega (ver docs/apuntes).
	Capitalizacion decimal.NullDecimal `json:"capitalizacion"`
	// Fuente identifica proveedor y feed, p. ej. "alpaca-iex".
	Fuente string `json:"fuente"`
	// ObtenidoEn es la hora en que ms03 consultó al proveedor.
	ObtenidoEn time.Time `json:"obtenidoEn"`
	// Desactualizado se marca al responder con un dato viejo porque el proveedor falló.
	Desactualizado bool `json:"desactualizado"`
}

var cien = decimal.NewFromInt(100)

// ConDerivados calcula los campos que salen de los datos del proveedor:
// spread = ask − bid (solo si hay ambas ofertas) y la variación contra el
// cierre anterior, en valor y en porcentaje (4 decimales).
func (c Cotizacion) ConDerivados() Cotizacion {
	c.Spread = decimal.NullDecimal{}
	if c.Bid.IsPositive() && c.Ask.IsPositive() {
		c.Spread = decimal.NewNullDecimal(c.Ask.Sub(c.Bid))
	}

	c.Variacion = decimal.NullDecimal{}
	c.VariacionPct = decimal.NullDecimal{}
	if c.CierreAnterior.Valid && c.CierreAnterior.Decimal.IsPositive() {
		variacion := c.UltimoPrecio.Sub(c.CierreAnterior.Decimal)
		c.Variacion = decimal.NewNullDecimal(variacion)
		c.VariacionPct = decimal.NewNullDecimal(variacion.Mul(cien).DivRound(c.CierreAnterior.Decimal, 4))
	}
	return c
}
