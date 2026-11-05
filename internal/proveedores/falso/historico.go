package falso

import (
	"context"
	"math"
	"time"

	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/historico"
)

// Barras genera una serie determinista alrededor del precio de la cotización
// cargada (una onda suave), para pruebas y para correr en local.
func (p *Proveedor) Barras(ctx context.Context, ticker string, intervalo historico.Intervalo, desde, hasta time.Time) (historico.Serie, error) {
	p.mu.Lock()
	p.llamadasBarras++
	espera, err := p.espera, p.err
	c, ok := p.datos[ticker]
	p.mu.Unlock()

	if espera > 0 {
		select {
		case <-time.After(espera):
		case <-ctx.Done():
			return historico.Serie{}, ctx.Err()
		}
	}
	if err != nil {
		return historico.Serie{}, err
	}
	serie := historico.Serie{Fuente: "falso"}
	if !ok {
		return serie, nil
	}

	base, _ := c.UltimoPrecio.Float64()
	paso := intervalo.Duracion()
	inicio := desde.UTC().Truncate(paso)
	i := 0
	for t := inicio; t.Before(hasta); t = t.Add(paso) {
		if intervalo == historico.Intervalo1Dia && (t.Weekday() == time.Saturday || t.Weekday() == time.Sunday) {
			continue
		}
		onda := math.Sin(float64(i)/6) * 0.03
		cierre := decimal.NewFromFloat(base * (1 + onda)).Round(2)
		serie.Barras = append(serie.Barras, historico.Barra{
			Hora: t, Apertura: cierre.Sub(decimal.NewFromFloat(0.10)),
			Maximo: cierre.Add(decimal.NewFromFloat(0.50)), Minimo: cierre.Sub(decimal.NewFromFloat(0.50)),
			Cierre: cierre, Volumen: 10000 + int64(i)*10,
		})
		i++
	}
	return serie, nil
}

// LlamadasBarras devuelve cuántas veces se pidió el histórico.
func (p *Proveedor) LlamadasBarras() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.llamadasBarras
}
