package api_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/api"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/cache"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/cotizaciones"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/estadisticas"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/proveedores/falso"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/series"
)

type estadisticasFalsas struct {
	r       series.Resultado
	err     error
	ventana string
}

func (e *estadisticasFalsas) Estadisticas(_ context.Context, _ string, ventana string) (series.Resultado, error) {
	e.ventana = ventana
	return e.r, e.err
}

func routerConEstadisticas(t *testing.T, e api.ConsultorEstadisticas) *gin.Engine {
	t.Helper()
	cfg := cotizaciones.Config{Frescura: time.Nanosecond, TTLRespaldo: time.Hour, TimeoutProveedor: time.Second}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := cotizaciones.NuevoServicio(falso.ConDatosDeEjemplo(), cache.NuevaMemoria(), cfg, cotizaciones.ConLogger(log))
	r := gin.New()
	api.Registrar(r, s, api.ConEstadisticas(e, log))
	return r
}

func TestIndicadoresConEstadisticas(t *testing.T) {
	cierres := []float64{10, 11, 12, 11, 13}
	puntos := make([]estadisticas.Punto, len(cierres))
	for i, c := range cierres {
		puntos[i] = estadisticas.Punto{Cierre: c, Maximo: c + 1, Minimo: c - 1, Volumen: 100}
	}
	falsas := &estadisticasFalsas{r: series.Resultado{
		Ticker: "TSLA", Ventana: series.Ventana1M,
		Resumen: estadisticas.Calcular(puntos, nil, true),
	}}
	r := routerConEstadisticas(t, falsas)

	var ind api.IndicadoresJSON
	if code := get(t, r, "/acciones/TSLA/indicadores?ventana=1m", &ind); code != http.StatusOK {
		t.Fatalf("código %d", code)
	}
	e := ind.Estadisticas
	if e == nil || falsas.ventana != "1M" {
		t.Fatalf("estadísticas: %+v (ventana %q)", e, falsas.ventana)
	}
	if e.Ventana != "1M" || e.Sesiones != 5 || *e.Media != "11.40" || *e.Varianza != "1.3000" ||
		*e.Desviacion != "1.14" || *e.Comportamiento.VolumenMedio != "100" || e.MediasMoviles.SMA20 != nil {
		t.Fatalf("estadísticas: %+v", *e)
	}
	if e.VolatilidadAnualPct == nil || e.EntropiaNormalizada == nil || e.Intervalos != 3 {
		t.Fatalf("volatilidad o entropía: %+v", *e)
	}

	// Ventana por defecto: 3M.
	_ = get(t, r, "/acciones/TSLA/indicadores", &ind)
	if falsas.ventana != "3M" {
		t.Errorf("ventana por defecto %q", falsas.ventana)
	}
}

func TestIndicadoresSinSeriesNiVentanaValida(t *testing.T) {
	falsas := &estadisticasFalsas{err: errors.New("db03 caído")}
	r := routerConEstadisticas(t, falsas)
	var ind api.IndicadoresJSON
	if code := get(t, r, "/acciones/TSLA/indicadores", &ind); code != http.StatusOK || ind.Estadisticas != nil {
		t.Fatalf("si las series fallan, indicadores sin estadísticas: %d %+v", code, ind)
	}
	falsas.err = series.ErrSinDatos
	if code := get(t, r, "/acciones/TSLA/indicadores", &ind); code != http.StatusOK || ind.Estadisticas != nil {
		t.Fatalf("sin datos: %d", code)
	}
	var e api.ErrorJSON
	if code := get(t, r, "/acciones/TSLA/indicadores?ventana=5A", &e); code != http.StatusBadRequest || e.Error != "ventana_invalida" {
		t.Fatalf("ventana inválida: %d %+v", code, e)
	}
}
