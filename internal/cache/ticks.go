package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/redis/go-redis/v9"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/ticks"
)

// PrefijoTicks es el prefijo de los canales de precios en tiempo real (db04).
const PrefijoTicks = "ticks."

// CanalTicks devuelve el canal Pub/Sub de un ticker: ticks.{ticker}.
func CanalTicks(ticker string) string { return PrefijoTicks + ticker }

// PublicadorTicks publica cada tick en su canal de db04 (Redis Pub/Sub). Un
// mensaje sin suscriptores se pierde, y está bien: el siguiente lo reemplaza.
type PublicadorTicks struct {
	cliente redis.UniversalClient
}

// NuevoPublicadorTicks crea el adaptador sobre un cliente ya configurado.
func NuevoPublicadorTicks(cliente redis.UniversalClient) *PublicadorTicks {
	return &PublicadorTicks{cliente: cliente}
}

// Publicar envía todos los ticks en un pipeline.
func (p *PublicadorTicks) Publicar(ctx context.Context, lista []ticks.Tick) error {
	_, err := p.cliente.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for _, t := range lista {
			datos, err := json.Marshal(t)
			if err != nil {
				return err
			}
			pipe.Publish(ctx, CanalTicks(t.Ticker), datos)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("publicar ticks en redis: %w", err)
	}
	return nil
}

// DemandaTicks lee qué canales ticks.* tienen al menos un suscriptor
// (PUBSUB CHANNELS). Así ms03 no necesita un contrato aparte con ms07 y ms13:
// basta con que se suscriban con SUBSCRIBE (no PSUBSCRIBE) al canal del ticker.
type DemandaTicks struct {
	cliente redis.UniversalClient
}

// NuevaDemandaTicks crea el adaptador sobre un cliente ya configurado.
func NuevaDemandaTicks(cliente redis.UniversalClient) *DemandaTicks {
	return &DemandaTicks{cliente: cliente}
}

// Tickers devuelve los tickers de los canales con suscriptores.
func (d *DemandaTicks) Tickers(ctx context.Context) ([]string, error) {
	canales, err := d.cliente.PubSubChannels(ctx, PrefijoTicks+"*").Result()
	if err != nil {
		return nil, fmt.Errorf("leer canales de ticks en redis: %w", err)
	}
	salida := make([]string, 0, len(canales))
	for _, c := range canales {
		salida = append(salida, strings.TrimPrefix(c, PrefijoTicks))
	}
	return salida, nil
}
