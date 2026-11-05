package historico

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/cotizaciones"
)

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func barra(hora time.Time, apertura, maximo, minimo, cierre string) Barra {
	return Barra{Hora: hora, Apertura: d(apertura), Maximo: d(maximo), Minimo: d(minimo), Cierre: d(cierre), Volumen: 100}
}

// proveedor de prueba: devuelve barras fijas y cuenta las llamadas.
type proveedor struct {
	mu       sync.Mutex
	barras   []Barra
	err      error
	llamadas int
	pedido   struct {
		intervalo   Intervalo
		desde, hast time.Time
	}
}

func (p *proveedor) Barras(_ context.Context, _ string, intervalo Intervalo, desde, hasta time.Time) (Serie, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.llamadas++
	p.pedido.intervalo, p.pedido.desde, p.pedido.hast = intervalo, desde, hasta
	if p.err != nil {
		return Serie{}, p.err
	}
	return Serie{Fuente: "prueba", Barras: p.barras}, nil
}

// cache de prueba en memoria, con fallo opcional.
type cacheFalsa struct {
	datos map[string]Historico
	err   error
}

func (c *cacheFalsa) Leer(_ context.Context, t string, r Rango) (Historico, bool, error) {
	if c.err != nil {
		return Historico{}, false, c.err
	}
	h, ok := c.datos[t+string(r)]
	return h, ok, nil
}

func (c *cacheFalsa) Guardar(_ context.Context, h Historico, _ time.Duration) error {
	if c.err != nil {
		return c.err
	}
	c.datos[h.Ticker+string(h.Rango)] = h
	return nil
}

var silencioso = slog.New(slog.NewTextHandler(io.Discard, nil))

// Martes 4 de noviembre de 2026, 18:00 en Nueva York (mercado cerrado).
var ahora = time.Date(2026, 11, 4, 23, 0, 0, 0, time.UTC)

func diarias() []Barra {
	return []Barra{
		barra(time.Date(2026, 11, 2, 5, 0, 0, 0, time.UTC), "320", "330", "318.50", "325.60"),
		barra(time.Date(2026, 11, 3, 5, 0, 0, 0, time.UTC), "326", "332", "324.19", "331.70"),
		barra(time.Date(2026, 11, 4, 5, 0, 0, 0, time.UTC), "341.88", "354.47", "341.01", "349.555"),
	}
}

func nuevo(p *proveedor, c *cacheFalsa, reloj *time.Time) *Servicio {
	return NuevoServicio(p, c, Config{TTLRespaldo: 24 * time.Hour, TimeoutProveedor: time.Second},
		ConLogger(silencioso), ConReloj(func() time.Time { return *reloj }))
}

func TestEstadisticas(t *testing.T) {
	e := calcular(diarias())
	if !e.Promedio.Equal(d("335.6183")) { // (325.60 + 331.70 + 349.555) / 3
		t.Fatalf("promedio = %s", e.Promedio)
	}
	if !e.Minimo.Equal(d("318.50")) || !e.MinimoEn.Equal(diarias()[0].Hora) {
		t.Fatalf("mínimo = %s en %v", e.Minimo, e.MinimoEn)
	}
	if !e.Maximo.Equal(d("354.47")) || !e.MaximoEn.Equal(diarias()[2].Hora) {
		t.Fatalf("máximo = %s en %v", e.Maximo, e.MaximoEn)
	}
	if !e.Variacion.Equal(d("23.955")) || !e.VariacionPct.Equal(d("7.3572")) {
		t.Fatalf("variación = %s (%s %%)", e.Variacion, e.VariacionPct)
	}
}

func TestConsultaGuardaYSirveDesdeCache(t *testing.T) {
	p := &proveedor{barras: diarias()}
	c := &cacheFalsa{datos: map[string]Historico{}}
	reloj := ahora
	s := nuevo(p, c, &reloj)

	h, err := s.Consultar(context.Background(), "aapl", "1M")
	if err != nil {
		t.Fatal(err)
	}
	if h.Ticker != "AAPL" || h.Intervalo != Intervalo1Dia || len(h.Barras) != 3 || h.Fuente != "prueba" ||
		!h.Desde.Equal(diarias()[0].Hora) || !h.Hasta.Equal(diarias()[2].Hora) || !h.ObtenidoEn.Equal(ahora) {
		t.Fatalf("histórico inesperado: %+v", h)
	}
	if !p.pedido.desde.Equal(ahora.AddDate(0, -1, 0)) {
		t.Fatalf("desde = %v", p.pedido.desde)
	}

	reloj = ahora.Add(59 * time.Minute)
	if _, err := s.Consultar(context.Background(), "AAPL", "1M"); err != nil || p.llamadas != 1 {
		t.Fatalf("debía salir de la caché: llamadas=%d err=%v", p.llamadas, err)
	}
	reloj = ahora.Add(61 * time.Minute)
	if _, err := s.Consultar(context.Background(), "AAPL", "1M"); err != nil || p.llamadas != 2 {
		t.Fatalf("debía volver al proveedor: llamadas=%d err=%v", p.llamadas, err)
	}
}

func TestProveedorCaido(t *testing.T) {
	p := &proveedor{barras: diarias()}
	c := &cacheFalsa{datos: map[string]Historico{}}
	reloj := ahora
	s := nuevo(p, c, &reloj)
	if _, err := s.Consultar(context.Background(), "AAPL", "3M"); err != nil {
		t.Fatal(err)
	}
	p.err = errors.New("caído")
	reloj = ahora.Add(2 * time.Hour)

	h, err := s.Consultar(context.Background(), "AAPL", "3M")
	if err != nil || !h.Desactualizado || !h.ObtenidoEn.Equal(ahora) {
		t.Fatalf("con dato viejo: %+v %v", h, err)
	}
	if _, err := s.Consultar(context.Background(), "MSFT", "3M"); !errors.Is(err, ErrProveedorNoDisponible) {
		t.Fatalf("sin dato: %v", err)
	}
}

func TestSinBarrasEsSinDatos(t *testing.T) {
	reloj := ahora
	s := nuevo(&proveedor{}, &cacheFalsa{datos: map[string]Historico{}}, &reloj)
	if _, err := s.Consultar(context.Background(), "ZZZZ", "1A"); !errors.Is(err, ErrSinDatos) {
		t.Fatalf("se esperaba ErrSinDatos, llegó %v", err)
	}
}

func TestCacheCaidaNoTumbaLaConsulta(t *testing.T) {
	reloj := ahora
	s := nuevo(&proveedor{barras: diarias()}, &cacheFalsa{err: errors.New("redis caído")}, &reloj)
	if _, err := s.Consultar(context.Background(), "AAPL", "1M"); err != nil {
		t.Fatal(err)
	}
}

func TestValidaciones(t *testing.T) {
	reloj := ahora
	p := &proveedor{barras: diarias()}
	s := nuevo(p, &cacheFalsa{datos: map[string]Historico{}}, &reloj)
	if _, err := s.Consultar(context.Background(), "AAPL", "2Y"); !errors.Is(err, ErrRangoInvalido) {
		t.Fatalf("rango: %v", err)
	}
	var inv *cotizaciones.TickersInvalidosError
	if _, err := s.Consultar(context.Background(), "BRK.B", "1M"); !errors.As(err, &inv) {
		t.Fatalf("ticker: %v", err)
	}
	if p.llamadas != 0 {
		t.Fatal("una petición inválida no debe llegar al proveedor")
	}
}

func TestUnDiaDejaSoloLaUltimaSesionRegular(t *testing.T) {
	ny := nuevaYork
	en := func(dia, h, m int) time.Time { return time.Date(2026, 11, dia, h, m, 0, 0, ny) }
	barras := []Barra{
		barra(en(3, 15, 55), "1", "1", "1", "1"),   // sesión anterior
		barra(en(4, 8, 0), "1", "99", "0.5", "1"),  // pre mercado: fuera
		barra(en(4, 9, 25), "1", "1", "1", "1"),    // 9:25–9:30: fuera
		barra(en(4, 9, 30), "2", "3", "2", "2.5"),  // apertura
		barra(en(4, 15, 55), "3", "4", "3", "3.5"), // última de la sesión
		barra(en(4, 16, 0), "1", "99", "0.5", "1"), // post mercado: fuera
	}
	got := filtrar(barras, definiciones[Rango1D])
	if len(got) != 2 || !got[0].Hora.Equal(en(4, 9, 30)) || !got[1].Hora.Equal(en(4, 15, 55)) {
		t.Fatalf("filtro 1D: %+v", got)
	}

	// Con barras de 1 h la de 9:00 se conserva porque incluye la apertura de 9:30.
	horarias := []Barra{barra(en(4, 8, 0), "1", "1", "1", "1"), barra(en(4, 9, 0), "1", "1", "1", "1"), barra(en(4, 16, 0), "1", "1", "1", "1")}
	if got := filtrar(horarias, definiciones[Rango1S]); len(got) != 1 || !got[0].Hora.Equal(en(4, 9, 0)) {
		t.Fatalf("filtro 1S: %+v", got)
	}
	if got := filtrar(diarias(), definiciones[Rango1A]); len(got) != 3 {
		t.Fatal("las barras diarias no se filtran")
	}
}

func TestDuraciones(t *testing.T) {
	if Intervalo5Min.Duracion() != 5*time.Minute || Intervalo1Hora.Duracion() != time.Hour || Intervalo1Dia.Duracion() != 24*time.Hour {
		t.Fatal("duraciones incorrectas")
	}
	for _, r := range []string{"1D", "1S", "1M", "3M", "1A"} {
		if _, err := ParsearRango(r); err != nil {
			t.Fatal(err)
		}
	}
}
