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
	"github.com/FinalPatrones/ms03-DatosMercado/internal/historico"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/proveedores/falso"
)

func routerHistorico(t *testing.T) (*gin.Engine, *falso.Proveedor) {
	t.Helper()
	prov := falso.ConDatosDeEjemplo()
	// Lunes 2 de noviembre de 2026 al mediodía en Nueva York.
	ahora := time.Date(2026, 11, 2, 17, 0, 0, 0, time.UTC)
	s := historico.NuevoServicio(prov, cache.NuevoHistoricoMemoria(),
		historico.Config{TTLRespaldo: time.Hour, TimeoutProveedor: time.Second},
		historico.ConLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		historico.ConReloj(func() time.Time { return ahora }))
	r := gin.New()
	api.RegistrarHistorico(r, s)
	return r, prov
}

func TestHistoricoPorRango(t *testing.T) {
	r, _ := routerHistorico(t)
	casos := map[string]string{"1d": "5Min", "1S": "1Hour", "1M": "1Day", "3M": "1Day", "1A": "1Day"}
	for rango, intervalo := range casos {
		var h api.HistoricoJSON
		if code := get(t, r, "/historico/aapl?rango="+rango, &h); code != http.StatusOK {
			t.Fatalf("%s → %d", rango, code)
		}
		if h.Ticker != "AAPL" || h.Intervalo != intervalo || len(h.Barras) == 0 || h.Fuente != "falso" {
			t.Fatalf("%s: %+v", rango, h)
		}
		e := h.Estadisticas
		if e.Promedio == "" || e.Minimo > e.Maximo || e.MinimoEn.IsZero() || e.MaximoEn.IsZero() {
			t.Fatalf("%s: estadísticas %+v", rango, e)
		}
		if len(h.Barras) > 2 && (e.Desviacion == nil || e.Volatilidad == nil || e.Entropia == nil) {
			t.Fatalf("%s: faltan desviación, volatilidad o entropía: %+v", rango, e)
		}
	}
	var h api.HistoricoJSON
	if code := get(t, r, "/historico/AAPL", &h); code != 200 || h.Rango != "1M" {
		t.Fatalf("sin rango debía usar 1M: %d %s", code, h.Rango)
	}
	if h.Barras[0].Cierre == "" || h.Barras[0].Volumen == 0 {
		t.Fatalf("barra: %+v", h.Barras[0])
	}
}

func TestHistoricoErrores(t *testing.T) {
	r, prov := routerHistorico(t)
	casos := []struct {
		ruta   string
		codigo int
		error  string
	}{
		{"/historico/AAPL?rango=2Y", 400, "rango_invalido"},
		{"/historico/BRK.B?rango=1M", 400, "ticker_invalido"},
		{"/historico/ZZZZ?rango=1M", 404, "sin_historico"},
	}
	for _, c := range casos {
		var e api.ErrorJSON
		if code := get(t, r, c.ruta, &e); code != c.codigo || e.Error != c.error {
			t.Errorf("%s → %d %+v", c.ruta, code, e)
		}
	}
	prov.FallarCon(errors.New("caído"))
	var e api.ErrorJSON
	if code := get(t, r, "/historico/MSFT?rango=1M", &e); code != 503 || e.Error != "proveedor_no_disponible" {
		t.Fatalf("caído → %d %+v", code, e)
	}
	if prov.LlamadasBarras() == 0 {
		t.Fatal("no se contó la llamada")
	}
}

type historicoRoto struct{}

func (historicoRoto) Consultar(context.Context, string, string) (historico.Historico, error) {
	return historico.Historico{}, errors.New("inesperado")
}

func TestHistoricoErrorInesperado(t *testing.T) {
	r := gin.New()
	api.RegistrarHistorico(r, historicoRoto{})
	var e api.ErrorJSON
	if code := get(t, r, "/historico/AAPL", &e); code != 500 {
		t.Fatalf("%d %+v", code, e)
	}
}
