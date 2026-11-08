// Package historico es el dominio de las series de precios de una acción para
// el gráfico del detalle (UI-INV-03): barras OHLCV por rango y sus
// estadísticas (promedio, mínimo y máximo). No conoce a Alpaca ni a Redis.
package historico

import (
	"context"
	"errors"
	"fmt"
	"time"

	// Zonas horarias embebidas: la imagen distroless no depende del sistema.
	_ "time/tzdata"

	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/estadisticas"
)

// Rango del gráfico.
type Rango string

// Rangos disponibles.
const (
	Rango1D Rango = "1D"
	Rango1S Rango = "1S"
	Rango1M Rango = "1M"
	Rango3M Rango = "3M"
	Rango1A Rango = "1A"
)

// Intervalo de cada barra.
type Intervalo string

// Intervalos usados por los rangos.
const (
	Intervalo5Min  Intervalo = "5Min"
	Intervalo1Hora Intervalo = "1Hour"
	Intervalo1Dia  Intervalo = "1Day"
)

// Duracion de una barra del intervalo.
func (i Intervalo) Duracion() time.Duration {
	switch i {
	case Intervalo5Min:
		return 5 * time.Minute
	case Intervalo1Hora:
		return time.Hour
	default:
		return 24 * time.Hour
	}
}

// ErrRangoInvalido: el rango pedido no existe.
var ErrRangoInvalido = errors.New("rango inválido: use 1D, 1S, 1M, 3M o 1A")

// definicion de cada rango: intervalo, cuánto atrás pedir y cuánto dura fresco en caché.
type definicion struct {
	intervalo Intervalo
	atras     func(time.Time) time.Time
	frescura  time.Duration
	// soloUltimaSesion deja únicamente las barras del último día con operaciones.
	soloUltimaSesion bool
}

var definiciones = map[Rango]definicion{
	// 5 días atrás para cubrir fines de semana y feriados; luego se deja la última sesión.
	Rango1D: {Intervalo5Min, func(t time.Time) time.Time { return t.AddDate(0, 0, -5) }, time.Minute, true},
	Rango1S: {Intervalo1Hora, func(t time.Time) time.Time { return t.AddDate(0, 0, -7) }, 5 * time.Minute, false},
	Rango1M: {Intervalo1Dia, func(t time.Time) time.Time { return t.AddDate(0, -1, 0) }, time.Hour, false},
	Rango3M: {Intervalo1Dia, func(t time.Time) time.Time { return t.AddDate(0, -3, 0) }, time.Hour, false},
	Rango1A: {Intervalo1Dia, func(t time.Time) time.Time { return t.AddDate(-1, 0, 0) }, time.Hour, false},
}

// ParsearRango valida el texto del rango.
func ParsearRango(s string) (Rango, error) {
	r := Rango(s)
	if _, ok := definiciones[r]; !ok {
		return "", fmt.Errorf("%w (llegó %q)", ErrRangoInvalido, s)
	}
	return r, nil
}

// Barra OHLCV. Los precios usan decimal, nunca float64.
type Barra struct {
	Hora     time.Time       `json:"t"`
	Apertura decimal.Decimal `json:"apertura"`
	Maximo   decimal.Decimal `json:"maximo"`
	Minimo   decimal.Decimal `json:"minimo"`
	Cierre   decimal.Decimal `json:"cierre"`
	Volumen  int64           `json:"volumen"`
}

// Serie es lo que entrega el proveedor.
type Serie struct {
	Fuente string
	Barras []Barra
}

// Estadisticas del rango.
type Estadisticas struct {
	// Promedio de los precios de cierre.
	Promedio decimal.Decimal `json:"promedio"`
	// Minimo y Maximo: el precio más bajo y el más alto negociados en el rango.
	Minimo   decimal.Decimal `json:"minimo"`
	MinimoEn time.Time       `json:"minimoEn"`
	Maximo   decimal.Decimal `json:"maximo"`
	MaximoEn time.Time       `json:"maximoEn"`
	// Variacion del primer cierre al último, en valor y en porcentaje.
	Variacion    decimal.Decimal `json:"variacion"`
	VariacionPct decimal.Decimal `json:"variacionPct"`
	// Desviacion estándar muestral de los cierres; nil con menos de dos barras.
	Desviacion *decimal.Decimal `json:"desviacion,omitempty"`
	// VolatilidadPct: desviación de los rendimientos logarítmicos entre barras, en %.
	VolatilidadPct *decimal.Decimal `json:"volatilidadPct,omitempty"`
	// Entropia normalizada (0–1) de esos rendimientos (paquete estadisticas).
	Entropia *decimal.Decimal `json:"entropia,omitempty"`
}

// Historico de una acción en un rango.
type Historico struct {
	Ticker         string       `json:"ticker"`
	Rango          Rango        `json:"rango"`
	Intervalo      Intervalo    `json:"intervalo"`
	Desde          time.Time    `json:"desde"`
	Hasta          time.Time    `json:"hasta"`
	Barras         []Barra      `json:"barras"`
	Estadisticas   Estadisticas `json:"estadisticas"`
	Fuente         string       `json:"fuente"`
	ObtenidoEn     time.Time    `json:"obtenidoEn"`
	Desactualizado bool         `json:"desactualizado"`
}

// ProveedorHistorico es el puerto hacia el proveedor de barras.
type ProveedorHistorico interface {
	Barras(ctx context.Context, ticker string, intervalo Intervalo, desde, hasta time.Time) (Serie, error)
}

// Cache guarda el histórico por ticker y rango (clave hist:{ticker}:{rango} en db04).
type Cache interface {
	Leer(ctx context.Context, ticker string, rango Rango) (Historico, bool, error)
	Guardar(ctx context.Context, h Historico, ttl time.Duration) error
}

var nuevaYork = cargarNuevaYork()

func cargarNuevaYork() *time.Location {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		panic(err) // no pasa: time/tzdata va embebido
	}
	return loc
}

// Horario regular de NYSE y NASDAQ en hora de Nueva York.
const (
	aperturaMin = 9*60 + 30
	cierreMin   = 16 * 60
)

// filtrar quita de las barras intradía lo que cae fuera de la sesión regular
// (el pre y post mercado de IEX es muy delgado y distorsiona mínimo y máximo) y,
// en 1D, deja solo el último día con operaciones.
func filtrar(barras []Barra, d definicion) []Barra {
	if d.intervalo == Intervalo1Dia {
		return barras
	}
	paso := d.intervalo.Duracion()
	salida := make([]Barra, 0, len(barras))
	for _, b := range barras {
		inicio := b.Hora.In(nuevaYork)
		minIni := inicio.Hour()*60 + inicio.Minute()
		minFin := minIni + int(paso/time.Minute)
		if minFin > aperturaMin && minIni < cierreMin {
			salida = append(salida, b)
		}
	}
	if d.soloUltimaSesion && len(salida) > 0 {
		dia := fechaNY(salida[len(salida)-1].Hora)
		i := len(salida)
		for i > 0 && fechaNY(salida[i-1].Hora) == dia {
			i--
		}
		salida = salida[i:]
	}
	return salida
}

func fechaNY(t time.Time) string { return t.In(nuevaYork).Format(time.DateOnly) }

var cien = decimal.NewFromInt(100)

// calcular obtiene promedio, mínimo, máximo y variación. Requiere al menos una barra.
func calcular(barras []Barra) Estadisticas {
	primera := barras[0]
	e := Estadisticas{
		Minimo: primera.Minimo, MinimoEn: primera.Hora,
		Maximo: primera.Maximo, MaximoEn: primera.Hora,
	}
	suma := decimal.Zero
	for _, b := range barras {
		suma = suma.Add(b.Cierre)
		if b.Minimo.LessThan(e.Minimo) {
			e.Minimo, e.MinimoEn = b.Minimo, b.Hora
		}
		if b.Maximo.GreaterThan(e.Maximo) {
			e.Maximo, e.MaximoEn = b.Maximo, b.Hora
		}
	}
	e.Promedio = suma.DivRound(decimal.NewFromInt(int64(len(barras))), 4)
	ultima := barras[len(barras)-1]
	e.Variacion = ultima.Cierre.Sub(primera.Cierre)
	if primera.Cierre.IsPositive() {
		e.VariacionPct = e.Variacion.Mul(cien).DivRound(primera.Cierre, 4)
	}
	puntos := make([]estadisticas.Punto, len(barras))
	for i, b := range barras {
		puntos[i] = estadisticas.Punto{Cierre: b.Cierre.InexactFloat64()}
	}
	r := estadisticas.Calcular(puntos, nil, false)
	e.Desviacion = redondear(r.Desviacion, 1, 4)
	e.VolatilidadPct = redondear(r.VolatilidadPeriodo, 100, 4)
	e.Entropia = redondear(r.EntropiaNormalizada, 1, 4)
	return e
}

// redondear pasa un float a decimal (por un factor) con los decimales dados.
func redondear(v *float64, factor float64, decimales int32) *decimal.Decimal {
	if v == nil {
		return nil
	}
	d := decimal.NewFromFloat(*v * factor).Round(decimales)
	return &d
}
