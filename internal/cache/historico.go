package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/historico"
)

// ClaveHistorico devuelve la clave de db04 para un histórico: hist:{ticker}:{rango}.
func ClaveHistorico(ticker string, rango historico.Rango) string {
	return "hist:" + ticker + ":" + string(rango)
}

// HistoricoRedis guarda el histórico en db04 como JSON.
type HistoricoRedis struct {
	cliente redis.UniversalClient
}

// NuevoHistoricoRedis crea el adaptador sobre un cliente ya configurado.
func NuevoHistoricoRedis(cliente redis.UniversalClient) *HistoricoRedis {
	return &HistoricoRedis{cliente: cliente}
}

// Leer devuelve el histórico guardado, si existe y se puede leer.
func (r *HistoricoRedis) Leer(ctx context.Context, ticker string, rango historico.Rango) (historico.Historico, bool, error) {
	texto, err := r.cliente.Get(ctx, ClaveHistorico(ticker, rango)).Bytes()
	if errors.Is(err, redis.Nil) {
		return historico.Historico{}, false, nil
	}
	if err != nil {
		return historico.Historico{}, false, fmt.Errorf("leer histórico de redis: %w", err)
	}
	var h historico.Historico
	if err := json.Unmarshal(texto, &h); err != nil {
		return historico.Historico{}, false, nil // dato corrupto: se vuelve a pedir
	}
	return h, true, nil
}

// Guardar escribe el histórico con su TTL.
func (r *HistoricoRedis) Guardar(ctx context.Context, h historico.Historico, ttl time.Duration) error {
	datos, err := json.Marshal(h)
	if err != nil {
		return err
	}
	if err := r.cliente.Set(ctx, ClaveHistorico(h.Ticker, h.Rango), datos, ttl).Err(); err != nil {
		return fmt.Errorf("guardar histórico en redis: %w", err)
	}
	return nil
}

// HistoricoMemoria es la caché de histórico en proceso, solo para desarrollo local.
type HistoricoMemoria struct {
	mu      sync.Mutex
	datos   map[string]entradaHistorico
	ahoraFn func() time.Time
}

type entradaHistorico struct {
	h     historico.Historico
	vence time.Time
}

// NuevoHistoricoMemoria crea una caché vacía.
func NuevoHistoricoMemoria() *HistoricoMemoria {
	return &HistoricoMemoria{datos: map[string]entradaHistorico{}, ahoraFn: time.Now}
}

// Leer devuelve la entrada si no ha vencido.
func (m *HistoricoMemoria) Leer(_ context.Context, ticker string, rango historico.Rango) (historico.Historico, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.datos[ClaveHistorico(ticker, rango)]
	if !ok || !m.ahoraFn().Before(e.vence) {
		return historico.Historico{}, false, nil
	}
	return e.h, true, nil
}

// Guardar escribe la entrada con su vencimiento.
func (m *HistoricoMemoria) Guardar(_ context.Context, h historico.Historico, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.datos[ClaveHistorico(h.Ticker, h.Rango)] = entradaHistorico{h: h, vence: m.ahoraFn().Add(ttl)}
	return nil
}
