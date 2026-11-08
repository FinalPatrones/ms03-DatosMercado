package falso

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/ticks"
)

// IntervaloStreamPorDefecto: cada cuánto la sesión falsa emite un trade por ticker.
const IntervaloStreamPorDefecto = time.Second

var (
	precioInicial = decimal.NewFromInt(100)
	centavo       = decimal.New(1, -2)
	medioCentavo  = decimal.New(5, -3)
)

// ConIntervaloStream cambia el ritmo de la sesión falsa (pruebas).
func (p *Proveedor) ConIntervaloStream(d time.Duration) *Proveedor {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.intervaloStream = d
	return p
}

// Conectar implementa ticks.Proveedor: una sesión que mueve el precio de cada
// ticker suscrito en pasos de centavos, de forma determinista. Parte del
// último precio cargado (o de 100 si el ticker no está).
func (p *Proveedor) Conectar(ctx context.Context) (ticks.Sesion, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return nil, p.err
	}
	base := make(map[string]decimal.Decimal, len(p.datos))
	for t, c := range p.datos {
		base[t] = c.UltimoPrecio
	}
	intervalo := p.intervaloStream
	if intervalo <= 0 {
		intervalo = IntervaloStreamPorDefecto
	}
	return &sesionFalsa{base: base, precios: map[string]decimal.Decimal{}, intervalo: intervalo}, nil
}

type sesionFalsa struct {
	base      map[string]decimal.Decimal
	intervalo time.Duration

	mu      sync.Mutex
	precios map[string]decimal.Decimal // tickers suscritos y su último precio
	paso    int64
}

func (s *sesionFalsa) Suscribir(_ context.Context, alta, baja []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range baja {
		delete(s.precios, t)
	}
	for _, t := range alta {
		precio, ok := s.base[t]
		if !ok {
			precio = precioInicial
		}
		s.precios[t] = precio
	}
	return nil
}

// Leer espera un intervalo y emite una oferta y un trade por ticker suscrito.
func (s *sesionFalsa) Leer(ctx context.Context) ([]ticks.Evento, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(s.intervalo):
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paso++
	ahora := time.Now().UTC()
	tickers := make([]string, 0, len(s.precios))
	for t := range s.precios {
		tickers = append(tickers, t)
	}
	sort.Strings(tickers)
	eventos := make([]ticks.Evento, 0, 2*len(tickers))
	for i, t := range tickers {
		// Variación entre −5 y +5 centavos, distinta por ticker y por paso.
		variacion := centavo.Mul(decimal.NewFromInt((s.paso*7+int64(i)*3)%11 - 5))
		precio := s.precios[t].Add(variacion)
		if !precio.IsPositive() {
			precio = centavo
		}
		s.precios[t] = precio
		eventos = append(eventos,
			ticks.Evento{Tipo: ticks.Oferta, Ticker: t, Bid: precio.Sub(medioCentavo), Ask: precio.Add(medioCentavo),
				En: ahora, Fuente: "falso"},
			ticks.Evento{Tipo: ticks.Trade, Ticker: t, Precio: precio, Tamano: decimal.NewFromInt(int64(10 + i)),
				En: ahora, Fuente: "falso"},
		)
	}
	return eventos, nil
}

func (s *sesionFalsa) Cerrar() {}
