package cotizaciones_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/cache"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/cotizaciones"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/proveedores/falso"
)

var errCaido = errors.New("alpaca caído")

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func cot(ticker, precio, bid, ask, cierre string) cotizaciones.Cotizacion {
	return cotizaciones.Cotizacion{
		Ticker: ticker, UltimoPrecio: d(precio), Bid: d(bid), Ask: d(ask),
		Volumen: 1000, CierreAnterior: decimal.NewNullDecimal(d(cierre)), Fuente: "falso",
	}
}

// reloj controlable para las pruebas de frescura.
type reloj struct {
	mu sync.Mutex
	t  time.Time
}

func (r *reloj) ahora() time.Time { r.mu.Lock(); defer r.mu.Unlock(); return r.t }
func (r *reloj) avanzar(d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.t = r.t.Add(d)
}

type entorno struct {
	prov  *falso.Proveedor
	redis *miniredis.Miniredis
	reloj *reloj
	srv   *cotizaciones.Servicio
}

func nuevoEntorno(t *testing.T) *entorno {
	t.Helper()
	mr := miniredis.RunT(t)
	cliente := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = cliente.Close() })
	prov := falso.Nuevo(
		cot("AAPL", "227.48", "227.45", "227.52", "225.10"),
		cot("MSFT", "431.15", "431.10", "431.22", "433.80"),
	)
	r := &reloj{t: time.Date(2026, 11, 2, 15, 0, 0, 0, time.UTC)}
	cfg := cotizaciones.Config{Frescura: 10 * time.Second, TTLRespaldo: 24 * time.Hour, TimeoutProveedor: 200 * time.Millisecond}
	srv := cotizaciones.NuevoServicio(prov, cache.NuevoRedis(cliente), cfg,
		cotizaciones.ConReloj(r.ahora), cotizaciones.ConLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	return &entorno{prov: prov, redis: mr, reloj: r, srv: srv}
}

func TestFalloDeCacheLlamaUnaVezAlProveedorYGuarda(t *testing.T) {
	e := nuevoEntorno(t)
	res, err := e.srv.Consultar(context.Background(), []string{"aapl", "MSFT"})
	if err != nil {
		t.Fatal(err)
	}
	if got := e.prov.Llamadas(); len(got) != 1 || len(got[0]) != 2 {
		t.Fatalf("se esperaba una sola llamada con 2 tickers, hubo %v", got)
	}
	if len(res.Cotizaciones) != 2 || res.Cotizaciones[0].Ticker != "AAPL" || res.Cotizaciones[1].Ticker != "MSFT" {
		t.Fatalf("cotizaciones inesperadas: %+v", res.Cotizaciones)
	}
	if !e.redis.Exists("cot:AAPL") || !e.redis.Exists("cot:MSFT") {
		t.Fatal("no se guardó en db04")
	}
	if ttl := e.redis.TTL("cot:AAPL"); ttl != 24*time.Hour {
		t.Fatalf("TTL de respaldo = %v, se esperaba 24h", ttl)
	}
	if !res.Cotizaciones[0].ObtenidoEn.Equal(e.reloj.ahora()) || res.Cotizaciones[0].Desactualizado {
		t.Fatalf("obtenidoEn/desactualizado incorrectos: %+v", res.Cotizaciones[0])
	}
}

func TestAciertoDeCacheNoLlamaAlProveedor(t *testing.T) {
	e := nuevoEntorno(t)
	ctx := context.Background()
	if _, err := e.srv.Consultar(ctx, []string{"AAPL", "MSFT"}); err != nil {
		t.Fatal(err)
	}
	e.reloj.avanzar(9 * time.Second)
	res, err := e.srv.Consultar(ctx, []string{"MSFT", "AAPL"})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(e.prov.Llamadas()); n != 1 {
		t.Fatalf("la segunda consulta no debía ir al proveedor; llamadas = %d", n)
	}
	if res.Cotizaciones[0].Ticker != "MSFT" || !res.Cotizaciones[0].UltimoPrecio.Equal(d("431.15")) {
		t.Fatalf("dato de caché incorrecto: %+v", res.Cotizaciones[0])
	}
}

func TestSoloPideLosQueFaltanOVencieron(t *testing.T) {
	e := nuevoEntorno(t)
	ctx := context.Background()
	if _, err := e.srv.Consultar(ctx, []string{"AAPL"}); err != nil {
		t.Fatal(err)
	}
	e.reloj.avanzar(5 * time.Second)
	if _, err := e.srv.Consultar(ctx, []string{"AAPL", "MSFT"}); err != nil {
		t.Fatal(err)
	}
	e.reloj.avanzar(6 * time.Second) // AAPL ya tiene 11 s; MSFT 6 s
	if _, err := e.srv.Consultar(ctx, []string{"AAPL", "MSFT"}); err != nil {
		t.Fatal(err)
	}
	got := e.prov.Llamadas()
	want := [][]string{{"AAPL"}, {"MSFT"}, {"AAPL"}}
	if len(got) != len(want) {
		t.Fatalf("llamadas = %v, se esperaba %v", got, want)
	}
	for i := range want {
		if len(got[i]) != 1 || got[i][0] != want[i][0] {
			t.Fatalf("llamadas = %v, se esperaba %v", got, want)
		}
	}
}

func TestProveedorFallaConDatoViejoDevuelveDesactualizado(t *testing.T) {
	e := nuevoEntorno(t)
	ctx := context.Background()
	if _, err := e.srv.Consultar(ctx, []string{"AAPL"}); err != nil {
		t.Fatal(err)
	}
	primera := e.reloj.ahora()
	e.reloj.avanzar(2 * time.Minute)
	e.prov.FallarCon(errCaido)

	res, err := e.srv.Consultar(ctx, []string{"AAPL"})
	if err != nil {
		t.Fatalf("con dato viejo no debe fallar: %v", err)
	}
	c := res.Cotizaciones[0]
	if !c.Desactualizado || !c.ObtenidoEn.Equal(primera) {
		t.Fatalf("se esperaba desactualizado con la hora original: %+v", c)
	}
}

func TestProveedorFallaSinDatoDevuelveNoDisponible(t *testing.T) {
	e := nuevoEntorno(t)
	e.prov.FallarCon(errCaido)
	res, err := e.srv.Consultar(context.Background(), []string{"AAPL"})
	if !errors.Is(err, cotizaciones.ErrProveedorNoDisponible) {
		t.Fatalf("se esperaba ErrProveedorNoDisponible, llegó %v", err)
	}
	if len(res.NoDisponibles) != 1 || res.NoDisponibles[0] != "AAPL" {
		t.Fatalf("noDisponibles = %v", res.NoDisponibles)
	}
}

func TestProveedorLentoCortaPorTimeoutYUsaRespaldo(t *testing.T) {
	e := nuevoEntorno(t)
	ctx := context.Background()
	if _, err := e.srv.Consultar(ctx, []string{"AAPL"}); err != nil {
		t.Fatal(err)
	}
	e.reloj.avanzar(time.Minute)
	e.prov.Demorar(5 * time.Second)

	inicio := time.Now()
	res, err := e.srv.Consultar(ctx, []string{"AAPL", "MSFT"})
	if time.Since(inicio) > 2*time.Second {
		t.Fatal("no se respetó el timeout del proveedor")
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Cotizaciones) != 1 || !res.Cotizaciones[0].Desactualizado {
		t.Fatalf("se esperaba AAPL desactualizado: %+v", res.Cotizaciones)
	}
	if len(res.NoDisponibles) != 1 || res.NoDisponibles[0] != "MSFT" {
		t.Fatalf("MSFT debía quedar no disponible: %v", res.NoDisponibles)
	}
}

func TestTickerDesconocidoNoTumbaElLote(t *testing.T) {
	e := nuevoEntorno(t)
	res, err := e.srv.Consultar(context.Background(), []string{"AAPL", "ZZZZ", "MSFT"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Cotizaciones) != 2 || len(res.NoEncontrados) != 1 || res.NoEncontrados[0] != "ZZZZ" {
		t.Fatalf("resultado inesperado: %+v", res)
	}
}

func TestRedisCaidoSigueRespondiendoDesdeElProveedor(t *testing.T) {
	e := nuevoEntorno(t)
	e.redis.Close()
	res, err := e.srv.Consultar(context.Background(), []string{"AAPL"})
	if err != nil || len(res.Cotizaciones) != 1 {
		t.Fatalf("se esperaba responder sin caché: %+v, %v", res, err)
	}
}

func TestPeticionesSimultaneasCompartenLaLlamada(t *testing.T) {
	e := nuevoEntorno(t)
	e.prov.Demorar(100 * time.Millisecond)
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.srv.Consultar(context.Background(), []string{"AAPL", "MSFT"}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := len(e.prov.Llamadas()); n != 1 {
		t.Fatalf("10 peticiones simultáneas debían hacer 1 llamada, hicieron %d", n)
	}
}

func TestIgnoraTickersQueNoSePidieron(t *testing.T) {
	e := nuevoEntorno(t)
	e.prov.Fijar(cot("KO", "68.31", "68.30", "68.33", "68.31"))
	res, err := e.srv.Consultar(context.Background(), []string{"KO"})
	if err != nil || len(res.Cotizaciones) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if e.redis.Exists("cot:AAPL") {
		t.Fatal("no debía guardar tickers no pedidos")
	}
}

func TestValidacionDeTickers(t *testing.T) {
	e := nuevoEntorno(t)
	casos := []struct {
		nombre  string
		entrada []string
		err     error
	}{
		{"vacío", []string{" ", ""}, cotizaciones.ErrSinTickers},
		{"números", []string{"AAPL", "BRK1"}, nil},
		{"largo", []string{"ABCDEF"}, nil},
		{"punto", []string{"BRK.B"}, nil},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			_, err := e.srv.Consultar(context.Background(), c.entrada)
			if c.err != nil {
				if !errors.Is(err, c.err) {
					t.Fatalf("se esperaba %v, llegó %v", c.err, err)
				}
				return
			}
			var inv *cotizaciones.TickersInvalidosError
			if !errors.As(err, &inv) || inv.Error() == "" {
				t.Fatalf("se esperaba TickersInvalidosError, llegó %v", err)
			}
		})
	}
	if len(e.prov.Llamadas()) != 0 {
		t.Fatal("una petición inválida no debe llegar al proveedor")
	}
}

func TestMaximoDeTickers(t *testing.T) {
	letras := "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	var muchos []string
	for i := range cotizaciones.MaxTickersPorPeticion + 1 {
		muchos = append(muchos, string(letras[i/26])+string(letras[i%26]))
	}
	if _, err := cotizaciones.NormalizarTickers(muchos); !errors.Is(err, cotizaciones.ErrDemasiadosTickers) {
		t.Fatalf("se esperaba ErrDemasiadosTickers, llegó %v", err)
	}
	normal, err := cotizaciones.NormalizarTickers([]string{" aapl", "AAPL", "msft "})
	if err != nil || len(normal) != 2 || normal[0] != "AAPL" || normal[1] != "MSFT" {
		t.Fatalf("normalización incorrecta: %v %v", normal, err)
	}
}

func TestCalculoDeSpreadYVariacion(t *testing.T) {
	c := cot("AAPL", "227.48", "227.45", "227.52", "225.10").ConDerivados()
	if !c.Spread.Valid || !c.Spread.Decimal.Equal(d("0.07")) {
		t.Fatalf("spread = %v, se esperaba 0.07", c.Spread)
	}
	if !c.Variacion.Decimal.Equal(d("2.38")) {
		t.Fatalf("variación = %v, se esperaba 2.38", c.Variacion)
	}
	if !c.VariacionPct.Decimal.Equal(d("1.0573")) {
		t.Fatalf("variación %% = %v, se esperaba 1.0573", c.VariacionPct)
	}

	// Sin decimales binarios: 0.1 + 0.2 = 0.3 exacto.
	exacto := cot("X", "0.3", "0.1", "0.3", "0.1").ConDerivados()
	if !exacto.Spread.Decimal.Equal(d("0.2")) || !exacto.Variacion.Decimal.Equal(d("0.2")) {
		t.Fatalf("aritmética decimal incorrecta: %+v", exacto)
	}

	baja := cot("MSFT", "431.15", "431.10", "431.22", "433.80").ConDerivados()
	if !baja.Variacion.Decimal.Equal(d("-2.65")) || !baja.VariacionPct.Decimal.Equal(d("-0.6109")) {
		t.Fatalf("variación negativa incorrecta: %v %v", baja.Variacion, baja.VariacionPct)
	}
}

func TestSinOfertasOSinCierreLosDerivadosQuedanVacios(t *testing.T) {
	c := cotizaciones.Cotizacion{Ticker: "AAPL", UltimoPrecio: d("227.48"), Ask: d("227.52")}.ConDerivados()
	if c.Spread.Valid || c.Variacion.Valid || c.VariacionPct.Valid {
		t.Fatalf("se esperaban derivados nulos: %+v", c)
	}
}
