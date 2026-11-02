package cache

import (
	"context"
	"sync"
	"time"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/cotizaciones"
)

// Memoria es una caché en proceso para correr ms03 en local sin Redis.
// En la VPS siempre se usa Redis (REDIS_CACHE_URL).
type Memoria struct {
	mu      sync.Mutex
	datos   map[string]entrada
	ahoraFn func() time.Time
}

type entrada struct {
	cotizacion cotizaciones.Cotizacion
	vence      time.Time
}

// NuevaMemoria crea una caché vacía.
func NuevaMemoria() *Memoria {
	return &Memoria{datos: map[string]entrada{}, ahoraFn: time.Now}
}

// Leer devuelve las entradas no vencidas.
func (m *Memoria) Leer(_ context.Context, tickers []string) (map[string]cotizaciones.Cotizacion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ahora := m.ahoraFn()
	salida := make(map[string]cotizaciones.Cotizacion, len(tickers))
	for _, t := range tickers {
		if e, ok := m.datos[t]; ok && ahora.Before(e.vence) {
			salida[t] = e.cotizacion
		}
	}
	return salida, nil
}

// Guardar escribe las cotizaciones con su vencimiento.
func (m *Memoria) Guardar(_ context.Context, lista []cotizaciones.Cotizacion, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	vence := m.ahoraFn().Add(ttl)
	for _, c := range lista {
		m.datos[c.Ticker] = entrada{cotizacion: c, vence: vence}
	}
	return nil
}
