package cotizaciones

import (
	"context"
	"time"
)

// ProveedorCotizaciones es el puerto hacia el proveedor externo de datos de
// mercado. Hoy lo implementa Alpaca; mañana puede ser Polygon o Alpha Vantage
// sin tocar el resto del servicio.
//
// Recibe todos los tickers de una vez para que el adaptador haga una sola
// llamada por lote. Los tickers que el proveedor no conoce simplemente no
// vienen en la respuesta; un error significa que el proveedor no respondió.
type ProveedorCotizaciones interface {
	Cotizaciones(ctx context.Context, tickers []string) ([]Cotizacion, error)
}

// Cache guarda la última cotización de cada ticker (clave cot:{ticker} en db04).
type Cache interface {
	// Leer devuelve las cotizaciones guardadas; los tickers sin dato no aparecen en el mapa.
	Leer(ctx context.Context, tickers []string) (map[string]Cotizacion, error)
	// Guardar escribe las cotizaciones con el TTL dado.
	Guardar(ctx context.Context, cotizaciones []Cotizacion, ttl time.Duration) error
}
