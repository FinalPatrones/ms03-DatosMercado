package estadisticas_test

import (
	"math"
	"testing"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/estadisticas"
)

// Serie de referencia: 60 cierres; máximo = cierre × 1,012, mínimo = cierre × 0,991 y
// volumen = 1 000 000 + 37 000·i. Los valores esperados se calcularon con pandas 2 y
// numpy 2 (Series.mean/var/std, rolling(k).mean, numpy.histogram con la regla de
// Sturges); el script está en docs/apuntes/2026-11-08-historico-y-estadisticas.md.
var cierres = []float64{
	227.48, 225.10, 229.30, 231.05, 228.77, 226.40, 230.12, 233.80, 232.15, 235.60,
	234.02, 236.91, 233.45, 230.88, 229.10, 231.75, 234.40, 237.22, 239.05, 238.10,
	236.44, 240.18, 242.75, 241.30, 243.96, 245.12, 244.08, 246.70, 248.33, 247.10,
	245.55, 243.20, 244.90, 247.65, 249.80, 251.35, 250.02, 252.48, 254.10, 253.62,
	251.90, 249.40, 247.85, 250.33, 252.70, 255.18, 256.90, 255.44, 257.80, 259.95,
	258.40, 256.12, 254.70, 257.05, 259.60, 261.42, 260.05, 262.88, 264.30, 263.15,
}

func puntos(c []float64) []estadisticas.Punto {
	p := make([]estadisticas.Punto, len(c))
	for i, x := range c {
		p[i] = estadisticas.Punto{Cierre: x, Maximo: x * 1.012, Minimo: x * 0.991, Volumen: 1_000_000 + 37_000*int64(i)}
	}
	return p
}

func casi(t *testing.T, nombre string, obtenido *float64, esperado float64) {
	t.Helper()
	if obtenido == nil {
		t.Fatalf("%s: nil, se esperaba %.10f", nombre, esperado)
	}
	if math.Abs(*obtenido-esperado) > 1e-8*math.Max(1, math.Abs(esperado)) {
		t.Errorf("%s = %.10f, pandas dice %.10f", nombre, *obtenido, esperado)
	}
}

func TestCoincideConPandas(t *testing.T) {
	r := estadisticas.Calcular(puntos(cierres), nil, true)
	if r.N != 60 {
		t.Fatalf("N = %d", r.N)
	}
	casi(t, "media", r.Media, 245.14)
	casi(t, "varianza", r.Varianza, 121.7152644068)
	casi(t, "desviación", r.Desviacion, 11.0324641131)
	casi(t, "volatilidad del periodo", r.VolatilidadPeriodo, 0.0091524050)
	casi(t, "volatilidad anual", r.VolatilidadAnual, 0.1452899259)
	casi(t, "SMA20", r.MediasMoviles[20], 256.756)
	casi(t, "SMA50", r.MediasMoviles[50], 248.1726)
	if r.MediasMoviles[200] != nil {
		t.Error("SMA200 con 60 cierres debe ser nil")
	}
	if r.Intervalos != 7 {
		t.Errorf("intervalos = %d, numpy usó 7", r.Intervalos)
	}
	casi(t, "entropía", r.EntropiaBits, 2.3936859064)
	casi(t, "entropía normalizada", r.EntropiaNormalizada, 0.8526481236)
	casi(t, "rendimiento medio", r.RendimientoMedio, 0.0025131544)
	casi(t, "cambio absoluto medio", r.CambioAbsolutoMedio, 0.0087993301)
	casi(t, "rango medio", r.RangoMedio, 0.021)
	casi(t, "volumen medio", r.VolumenMedio, 2_091_500)
}

func TestVentanaConHistoriaParaLasMediasMoviles(t *testing.T) {
	r := estadisticas.Calcular(puntos(cierres[40:]), cierres, false)
	casi(t, "media de la ventana", r.Media, 256.756)
	casi(t, "varianza de la ventana", r.Varianza, 21.7732568421)
	casi(t, "volatilidad de la ventana", r.VolatilidadPeriodo, 0.0078915019)
	casi(t, "entropía de la ventana", r.EntropiaBits, 1.8129452763)
	casi(t, "SMA50 con la historia", r.MediasMoviles[50], 248.1726)
	if r.Intervalos != 6 {
		t.Errorf("intervalos = %d, numpy usó 6", r.Intervalos)
	}
	if r.VolatilidadAnual != nil {
		t.Error("sin anualizar no debe haber volatilidad anual")
	}
}

func TestSeriesCortasOPlanas(t *testing.T) {
	if r := estadisticas.Calcular(nil, nil, true); r.Media != nil || r.Varianza != nil || r.EntropiaBits != nil {
		t.Errorf("serie vacía: %+v", r)
	}
	uno := estadisticas.Calcular(puntos([]float64{10}), nil, true)
	casi(t, "media de uno", uno.Media, 10)
	if uno.Varianza != nil || uno.VolatilidadPeriodo != nil || uno.RendimientoMedio != nil {
		t.Error("con un cierre no hay varianza, volatilidad ni rendimientos")
	}
	plana := estadisticas.Calcular(puntos([]float64{5, 5, 5, 5}), nil, true)
	casi(t, "entropía de una serie plana", plana.EntropiaBits, 0)
	casi(t, "entropía normalizada plana", plana.EntropiaNormalizada, 0)
	casi(t, "volatilidad plana", plana.VolatilidadPeriodo, 0)
}

func TestPreciosNoPositivosSeSaltan(t *testing.T) {
	r := estadisticas.RendimientosLog([]float64{10, 0, 12, 12})
	if len(r) != 1 || r[0] != 0 {
		t.Errorf("rendimientos = %v", r)
	}
	if estadisticas.MediaMovil([]float64{1, 2}, 0) != nil {
		t.Error("ventana 0")
	}
	p := estadisticas.Calcular([]estadisticas.Punto{{Cierre: 0}, {Cierre: 2, Maximo: 3, Minimo: 1}}, nil, false)
	casi(t, "rango medio sin cierre 0", p.RangoMedio, 1)
	if p.RendimientoMedio != nil {
		t.Error("no hay rendimiento desde un cierre 0")
	}
}
