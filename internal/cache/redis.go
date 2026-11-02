// Package cache implementa el puerto cotizaciones.Cache.
package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/cotizaciones"
)

// Clave devuelve la clave de db04 para un ticker: cot:{ticker}.
// ms06 lee esta misma clave para valorizar el portafolio.
func Clave(ticker string) string { return "cot:" + ticker }

// Redis guarda las cotizaciones en db04 (redis-cache) como JSON.
type Redis struct {
	cliente redis.UniversalClient
}

// NuevoRedis crea el adaptador sobre un cliente ya configurado.
func NuevoRedis(cliente redis.UniversalClient) *Redis { return &Redis{cliente: cliente} }

// Leer hace un solo MGET para todos los tickers.
func (r *Redis) Leer(ctx context.Context, tickers []string) (map[string]cotizaciones.Cotizacion, error) {
	claves := make([]string, len(tickers))
	for i, t := range tickers {
		claves[i] = Clave(t)
	}
	valores, err := r.cliente.MGet(ctx, claves...).Result()
	if err != nil {
		return nil, fmt.Errorf("leer cotizaciones de redis: %w", err)
	}
	salida := make(map[string]cotizaciones.Cotizacion, len(tickers))
	for i, t := range tickers {
		if i >= len(valores) {
			break
		}
		texto, ok := valores[i].(string)
		if !ok {
			continue // la clave no existe
		}
		var c cotizaciones.Cotizacion
		if err := json.Unmarshal([]byte(texto), &c); err != nil {
			continue // dato corrupto: se trata como ausente y se vuelve a pedir
		}
		salida[t] = c
	}
	return salida, nil
}

// Guardar escribe todas las cotizaciones en un pipeline, cada una con su TTL.
func (r *Redis) Guardar(ctx context.Context, lista []cotizaciones.Cotizacion, ttl time.Duration) error {
	_, err := r.cliente.Pipelined(ctx, func(p redis.Pipeliner) error {
		for _, c := range lista {
			datos, err := json.Marshal(c)
			if err != nil {
				return err
			}
			p.Set(ctx, Clave(c.Ticker), datos, ttl)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("guardar cotizaciones en redis: %w", err)
	}
	return nil
}
