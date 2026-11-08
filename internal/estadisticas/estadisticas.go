// Package estadisticas calcula las estadísticas de una serie de precios (S5-09,
// HU-21): media, varianza, desviación, volatilidad, medias móviles, entropía y
// el comportamiento medio con el que ms07 compara para alertar. Son funciones
// puras sobre float64: los precios se guardan y se sirven como decimal, pero la
// raíz y el logaritmo no existen en aritmética decimal exacta, y el resultado se
// redondea al serializar.
//
// Fórmulas (las mismas de pandas y numpy, contra las que se prueban):
//
//   - media = Σcᵢ / n, sobre los cierres.
//   - varianza = Σ(cᵢ − media)² / (n − 1): muestral, como Series.var() (ddof = 1).
//   - desviación = √varianza.
//   - rendimiento logarítmico rᵢ = ln(cᵢ / cᵢ₋₁).
//   - volatilidad del periodo = desviación muestral de rᵢ; anualizada = × √252
//     (sesiones bursátiles por año). Solo tiene sentido anualizarla con barras diarias.
//   - media móvil simple SMAₖ = media de los últimos k cierres (Series.rolling(k).mean()).
//   - entropía de Shannon de los rendimientos: se agrupan en k = ⌈log₂ m⌉ + 1
//     intervalos de igual ancho entre el mínimo y el máximo (regla de Sturges,
//     numpy.histogram con bins = k), pⱼ = frecuencia relativa y H = −Σ pⱼ log₂ pⱼ
//     en bits. La normalizada es H / log₂ k, entre 0 (siempre el mismo
//     rendimiento) y 1 (rendimientos repartidos por igual): mide qué tan
//     impredecible es el movimiento diario.
//   - comportamiento medio: rendimiento simple medio (cᵢ / cᵢ₋₁ − 1), cambio
//     absoluto medio |cᵢ / cᵢ₋₁ − 1|, rango medio del día (máximoᵢ − mínimoᵢ) / cᵢ
//     y volumen medio.
package estadisticas

import (
	"math"
	"sort"
)

// SesionesPorAnio para anualizar la volatilidad diaria.
const SesionesPorAnio = 252

// Punto es una barra en float64: cierre, máximo, mínimo y volumen.
type Punto struct {
	Cierre, Maximo, Minimo float64
	Volumen                int64
}

// Resumen de una serie. Los punteros son nil cuando no hay datos suficientes
// (por ejemplo, la SMA de 200 con menos de 200 cierres).
type Resumen struct {
	N          int
	Media      *float64
	Varianza   *float64
	Desviacion *float64

	VolatilidadPeriodo *float64
	VolatilidadAnual   *float64

	// MediasMoviles por ventana (20, 50, 200).
	MediasMoviles map[int]*float64

	EntropiaBits        *float64
	EntropiaNormalizada *float64
	Intervalos          int

	RendimientoMedio    *float64
	CambioAbsolutoMedio *float64
	RangoMedio          *float64
	VolumenMedio        *float64
}

// VentanasMediaMovil que se calculan siempre.
var VentanasMediaMovil = []int{20, 50, 200}

func ptr(v float64) *float64 { return &v }

// Media aritmética; nil si no hay valores.
func Media(v []float64) *float64 {
	if len(v) == 0 {
		return nil
	}
	suma := 0.0
	for _, x := range v {
		suma += x
	}
	return ptr(suma / float64(len(v)))
}

// Varianza muestral (n − 1); nil con menos de dos valores.
func Varianza(v []float64) *float64 {
	if len(v) < 2 {
		return nil
	}
	m := *Media(v)
	suma := 0.0
	for _, x := range v {
		d := x - m
		suma += d * d
	}
	return ptr(suma / float64(len(v)-1))
}

// Desviacion estándar muestral.
func Desviacion(v []float64) *float64 {
	va := Varianza(v)
	if va == nil {
		return nil
	}
	return ptr(math.Sqrt(*va))
}

// RendimientosLog de cierres consecutivos; se saltan los pares con un precio no positivo.
func RendimientosLog(cierres []float64) []float64 {
	r := make([]float64, 0, max(len(cierres)-1, 0))
	for i := 1; i < len(cierres); i++ {
		if cierres[i-1] > 0 && cierres[i] > 0 {
			r = append(r, math.Log(cierres[i]/cierres[i-1]))
		}
	}
	return r
}

// MediaMovil simple de los últimos k cierres; nil si hay menos de k.
func MediaMovil(cierres []float64, k int) *float64 {
	if k <= 0 || len(cierres) < k {
		return nil
	}
	return Media(cierres[len(cierres)-k:])
}

// Entropia de Shannon (bits) de los valores agrupados con la regla de Sturges,
// la normalizada y la cantidad de intervalos. nil con menos de dos valores.
func Entropia(v []float64) (bits, normalizada *float64, intervalos int) {
	m := len(v)
	if m < 2 {
		return nil, nil, 0
	}
	k := int(math.Ceil(math.Log2(float64(m)))) + 1
	ordenados := append([]float64(nil), v...)
	sort.Float64s(ordenados)
	minimo, maximo := ordenados[0], ordenados[m-1]
	if maximo == minimo {
		// Todos iguales: un solo resultado posible, sin incertidumbre.
		return ptr(0), ptr(0), k
	}
	ancho := (maximo - minimo) / float64(k)
	conteos := make([]int, k)
	for _, x := range v {
		j := int((x - minimo) / ancho)
		if j >= k { // el máximo cae en el último intervalo (cerrado), como en numpy
			j = k - 1
		}
		conteos[j]++
	}
	h := 0.0
	for _, c := range conteos {
		if c > 0 {
			p := float64(c) / float64(m)
			h -= p * math.Log2(p)
		}
	}
	return ptr(h), ptr(h / math.Log2(float64(k))), k
}

// Calcular resume la serie (en orden cronológico). cierresHistoria son los
// cierres anteriores a la ventana más los de la ventana, para las medias móviles
// largas; si es nil se usan los de la ventana.
func Calcular(puntos []Punto, cierresHistoria []float64, anualizar bool) Resumen {
	n := len(puntos)
	cierres := make([]float64, n)
	for i, p := range puntos {
		cierres[i] = p.Cierre
	}
	if cierresHistoria == nil {
		cierresHistoria = cierres
	}
	r := Resumen{
		N:             n,
		Media:         Media(cierres),
		Varianza:      Varianza(cierres),
		Desviacion:    Desviacion(cierres),
		MediasMoviles: map[int]*float64{},
	}
	for _, k := range VentanasMediaMovil {
		r.MediasMoviles[k] = MediaMovil(cierresHistoria, k)
	}

	logs := RendimientosLog(cierres)
	r.VolatilidadPeriodo = Desviacion(logs)
	if anualizar && r.VolatilidadPeriodo != nil {
		r.VolatilidadAnual = ptr(*r.VolatilidadPeriodo * math.Sqrt(SesionesPorAnio))
	}
	r.EntropiaBits, r.EntropiaNormalizada, r.Intervalos = Entropia(logs)

	var simples, absolutos, rangos, volumenes []float64
	for i, p := range puntos {
		volumenes = append(volumenes, float64(p.Volumen))
		if p.Cierre > 0 {
			rangos = append(rangos, (p.Maximo-p.Minimo)/p.Cierre)
		}
		if i > 0 && cierres[i-1] > 0 {
			s := cierres[i]/cierres[i-1] - 1
			simples = append(simples, s)
			absolutos = append(absolutos, math.Abs(s))
		}
	}
	r.RendimientoMedio = Media(simples)
	r.CambioAbsolutoMedio = Media(absolutos)
	r.RangoMedio = Media(rangos)
	r.VolumenMedio = Media(volumenes)
	return r
}
