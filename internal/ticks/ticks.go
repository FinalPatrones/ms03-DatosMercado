// Package ticks lleva los precios en tiempo real del proveedor a db04: mantiene
// abierto el streaming, se suscribe solo a los tickers que alguien escucha y
// publica cada tick en el canal ticks.{ticker}. No conoce a Alpaca ni a Redis
// (puertos y adaptadores, igual que el paquete cotizaciones).
package ticks

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/shopspring/decimal"
)

// VersionMensaje es la versión del mensaje publicado en ticks.{ticker}.
const VersionMensaje = 1

// TipoEvento distingue los mensajes del proveedor que interesan.
type TipoEvento int

const (
	// Trade es una operación cerrada: trae precio y tamaño.
	Trade TipoEvento = iota + 1
	// Oferta es un cambio en la mejor oferta de compra (bid) y venta (ask).
	Oferta
)

// Evento es un mensaje del proveedor ya traducido al modelo interno.
type Evento struct {
	Tipo   TipoEvento
	Ticker string
	// Precio y Tamano solo vienen en un Trade.
	Precio decimal.Decimal
	Tamano decimal.Decimal
	// Bid y Ask solo vienen en una Oferta.
	Bid decimal.Decimal
	Ask decimal.Decimal
	En  time.Time
	// Fuente identifica proveedor y feed, p. ej. "alpaca-iex".
	Fuente string
}

// Tick es el mensaje que ms03 publica en ticks.{ticker} (db04). Es el contrato
// con ms07 y ms13 (ver contratos.md): montos como texto con toda su precisión.
type Tick struct {
	Version int    `json:"version"`
	Ticker  string `json:"ticker"`
	// Precio del último trade.
	Precio decimal.Decimal `json:"precio"`
	// Tamano del último trade, en acciones (puede ser fraccional).
	Tamano decimal.Decimal `json:"tamano"`
	// Bid y Ask valen null hasta que llega la primera oferta.
	Bid decimal.NullDecimal `json:"bid"`
	Ask decimal.NullDecimal `json:"ask"`
	// PrecioEn es la hora del último trade; En, la del último evento (trade u oferta).
	PrecioEn time.Time `json:"precioEn"`
	En       time.Time `json:"en"`
	Fuente   string    `json:"fuente"`
}

// NormalizarTicker valida el símbolo de un canal o de la configuración: letras
// A-Z y punto (BRK.B), empieza por letra y tiene de 1 a 10 caracteres. Admite
// FAKEPACA, el símbolo del feed de prueba de Alpaca.
func NormalizarTicker(crudo string) (string, error) {
	t := strings.ToUpper(strings.TrimSpace(crudo))
	if len(t) < 1 || len(t) > 10 || t[0] < 'A' || t[0] > 'Z' {
		return "", fmt.Errorf("ticker inválido %q", crudo)
	}
	for _, r := range t {
		if (r < 'A' || r > 'Z') && r != '.' {
			return "", fmt.Errorf("ticker inválido %q", crudo)
		}
	}
	return t, nil
}

// Agregador guarda el último estado de cada ticker y recuerda cuáles cambiaron
// desde la última publicación. Así una ráfaga de ofertas se publica como un solo
// tick por intervalo (el último gana): un tick perdido lo reemplaza el siguiente.
type Agregador struct {
	mu     sync.Mutex
	estado map[string]*Tick
	sucios map[string]bool
}

// NuevoAgregador crea un agregador vacío.
func NuevoAgregador() *Agregador {
	return &Agregador{estado: map[string]*Tick{}, sucios: map[string]bool{}}
}

// Aplicar incorpora un evento. Los trades atrasados (hora anterior al último
// trade conocido) se ignoran para que el precio no retroceda.
func (a *Agregador) Aplicar(e Evento) {
	a.mu.Lock()
	defer a.mu.Unlock()
	t, ok := a.estado[e.Ticker]
	if !ok {
		t = &Tick{Version: VersionMensaje, Ticker: e.Ticker}
		a.estado[e.Ticker] = t
	}
	switch e.Tipo {
	case Trade:
		if !e.Precio.IsPositive() || e.En.Before(t.PrecioEn) {
			return
		}
		t.Precio, t.Tamano, t.PrecioEn = e.Precio, e.Tamano, e.En
	case Oferta:
		t.Bid = nulo(e.Bid)
		t.Ask = nulo(e.Ask)
	default:
		return
	}
	if e.En.After(t.En) {
		t.En = e.En
	}
	t.Fuente = e.Fuente
	a.sucios[e.Ticker] = true
}

// Vaciar devuelve los ticks que cambiaron, ordenados por ticker, y los marca
// como publicados. Un ticker sin ningún trade todavía no se publica: el
// mensaje siempre lleva precio.
func (a *Agregador) Vaciar() []Tick {
	a.mu.Lock()
	defer a.mu.Unlock()
	salida := make([]Tick, 0, len(a.sucios))
	for ticker := range a.sucios {
		if t := a.estado[ticker]; t.Precio.IsPositive() {
			salida = append(salida, *t)
			delete(a.sucios, ticker)
		}
	}
	sort.Slice(salida, func(i, j int) bool { return salida[i].Ticker < salida[j].Ticker })
	return salida
}

// Olvidar descarta el estado de los tickers que dejaron de escucharse.
func (a *Agregador) Olvidar(tickers []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, t := range tickers {
		delete(a.estado, t)
		delete(a.sucios, t)
	}
}

func nulo(d decimal.Decimal) decimal.NullDecimal {
	if !d.IsPositive() {
		return decimal.NullDecimal{}
	}
	return decimal.NewNullDecimal(d)
}

// Proveedor es el puerto hacia el streaming del proveedor de datos (ext02 Alpaca).
type Proveedor interface {
	// Conectar abre y autentica una sesión.
	Conectar(ctx context.Context) (Sesion, error)
}

// Sesion es una conexión abierta con el proveedor. Leer y Suscribir pueden
// llamarse desde goroutines distintas.
type Sesion interface {
	// Suscribir agrega (alta) y quita (baja) tickers de la sesión.
	Suscribir(ctx context.Context, alta, baja []string) error
	// Leer bloquea hasta el siguiente mensaje y devuelve sus eventos (puede no
	// traer ninguno). Un *AvisoError no obliga a reconectar; otro error sí.
	Leer(ctx context.Context) ([]Evento, error)
	// Cerrar termina la sesión.
	Cerrar()
}

// Publicador es el puerto hacia el canal ticks.{ticker} (db04).
type Publicador interface {
	Publicar(ctx context.Context, ticks []Tick) error
}

// Demanda dice qué tickers tienen a alguien escuchando (ms07, ms13).
type Demanda interface {
	Tickers(ctx context.Context) ([]string, error)
}

// AvisoError es un error del proveedor que no tumba la sesión, p. ej. haber
// superado el límite de símbolos del plan.
type AvisoError struct {
	Codigo  int
	Mensaje string
}

func (e *AvisoError) Error() string {
	return fmt.Sprintf("aviso del proveedor %d: %s", e.Codigo, e.Mensaje)
}
