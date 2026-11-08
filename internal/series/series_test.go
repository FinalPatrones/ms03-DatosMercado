package series_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/historico"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/series"
)

// proveedorDiario entrega una barra por día hábil entre desde y hasta, con cierre
// 100 + día del año, y registra lo que se le pidió.
type proveedorDiario struct {
	mu      sync.Mutex
	pedidos []time.Time
	err     error
}

func (p *proveedorDiario) Barras(_ context.Context, _ string, _ historico.Intervalo, desde, hasta time.Time) (historico.Serie, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pedidos = append(p.pedidos, desde)
	if p.err != nil {
		return historico.Serie{}, p.err
	}
	var s historico.Serie
	for t := desde.Truncate(24 * time.Hour); !t.After(hasta); t = t.Add(24 * time.Hour) {
		if t.Before(desde) || t.Weekday() == time.Saturday || t.Weekday() == time.Sunday {
			continue
		}
		c := decimal.NewFromInt(int64(100 + t.YearDay()))
		s.Barras = append(s.Barras, historico.Barra{
			Hora: t, Apertura: c, Cierre: c, Maximo: c.Add(decimal.NewFromInt(1)),
			Minimo: c.Sub(decimal.NewFromInt(1)), Volumen: 1000,
		})
	}
	return s, nil
}

func silencioso() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestDescargaIncrementalYFrescura(t *testing.T) {
	ahora := time.Date(2026, 11, 9, 18, 0, 0, 0, time.UTC)
	prov := &proveedorDiario{}
	alm := series.NuevoAlmacenMemoria()
	s := series.NuevoServicio(prov, alm, series.ConfigPorDefecto(),
		series.ConLogger(silencioso()), series.ConReloj(func() time.Time { return ahora }))
	ctx := context.Background()

	r, err := s.Estadisticas(ctx, "aapl", "1m")
	if err != nil {
		t.Fatal(err)
	}
	if r.Ticker != "AAPL" || r.Ventana != series.Ventana1M || r.Resumen.N != 21 || r.Desactualizado {
		t.Fatalf("resultado: %+v", r)
	}
	if r.Resumen.MediasMoviles[200] == nil {
		t.Error("con año y medio de historia debe haber SMA200")
	}
	primeraDescarga := alm.Escrituras
	if primeraDescarga < 300 {
		t.Fatalf("la primera vez debe bajar ~año y medio, bajó %d barras", primeraDescarga)
	}

	// Dentro de la frescura no vuelve al proveedor.
	if _, err := s.Estadisticas(ctx, "AAPL", "3M"); err != nil {
		t.Fatal(err)
	}
	if len(prov.pedidos) != 1 {
		t.Fatalf("pedidos al proveedor = %d, se esperaba 1", len(prov.pedidos))
	}

	// Pasada la frescura pide solo desde la última barra guardada.
	ahora = ahora.Add(26 * time.Hour)
	if _, err := s.Estadisticas(ctx, "AAPL", "1A"); err != nil {
		t.Fatal(err)
	}
	if len(prov.pedidos) != 2 {
		t.Fatalf("pedidos = %d", len(prov.pedidos))
	}
	if got := prov.pedidos[1]; !got.Equal(time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("segunda descarga desde %v, se esperaba la última barra (9-nov)", got)
	}
	if nuevas := alm.Escrituras - primeraDescarga; nuevas > 2 {
		t.Errorf("la descarga incremental guardó %d barras", nuevas)
	}
}

func TestProveedorCaido(t *testing.T) {
	ahora := time.Date(2026, 11, 9, 18, 0, 0, 0, time.UTC)
	prov := &proveedorDiario{err: errors.New("503")}
	alm := series.NuevoAlmacenMemoria()
	s := series.NuevoServicio(prov, alm, series.ConfigPorDefecto(),
		series.ConLogger(silencioso()), series.ConReloj(func() time.Time { return ahora }))

	if _, err := s.Estadisticas(context.Background(), "AAPL", "1M"); !errors.Is(err, series.ErrProveedorNoDisponible) {
		t.Fatalf("sin barras guardadas: %v", err)
	}

	// Con barras guardadas responde con ellas y marca desactualizado.
	_ = alm.Guardar(context.Background(), "AAPL", []historico.Barra{
		{Hora: ahora.Add(-48 * time.Hour), Cierre: decimal.NewFromInt(10)},
		{Hora: ahora.Add(-24 * time.Hour), Cierre: decimal.NewFromInt(11)},
	})
	r, err := s.Estadisticas(context.Background(), "AAPL", "1M")
	if err != nil {
		t.Fatal(err)
	}
	if !r.Desactualizado || r.Resumen.N != 2 {
		t.Errorf("resultado: %+v", r)
	}
}

func TestSinDatosYEntradasInvalidas(t *testing.T) {
	s := series.NuevoServicio(&proveedorDiario{}, series.NuevoAlmacenMemoria(), series.Config{
		Frescura: time.Hour, Historia: 0, TimeoutProveedor: time.Second,
	}, series.ConLogger(silencioso()), series.ConReloj(func() time.Time {
		return time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC) // domingo: el proveedor no trae barras
	}))
	if _, err := s.Estadisticas(context.Background(), "AAPL", "1M"); !errors.Is(err, series.ErrSinDatos) {
		t.Errorf("sin barras: %v", err)
	}
	if _, err := s.Estadisticas(context.Background(), "AAPL", "5A"); !errors.Is(err, series.ErrVentanaInvalida) {
		t.Errorf("ventana: %v", err)
	}
	if _, err := s.Estadisticas(context.Background(), "BRK1", "1M"); err == nil {
		t.Error("ticker inválido")
	}
	if _, err := series.ParsearVentana(" 6m "); err != nil {
		t.Error(err)
	}
	// Servicio con la configuración por defecto y su reloj real.
	if series.NuevoServicio(&proveedorDiario{}, series.NuevoAlmacenMemoria(), series.ConfigPorDefecto()) == nil {
		t.Error("nil")
	}
}

// almacenFalla simula db03 caído.
type almacenFalla struct{ *series.AlmacenMemoria }

func (almacenFalla) Ultima(context.Context, string) (time.Time, bool, error) {
	return time.Time{}, false, errors.New("db03 caído")
}

func (almacenFalla) Leer(context.Context, string, time.Time) ([]historico.Barra, error) {
	return nil, errors.New("db03 caído")
}

func TestAlmacenCaido(t *testing.T) {
	s := series.NuevoServicio(&proveedorDiario{}, almacenFalla{series.NuevoAlmacenMemoria()}, series.ConfigPorDefecto(), series.ConLogger(silencioso()))
	if _, err := s.Estadisticas(context.Background(), "AAPL", "1M"); err == nil {
		t.Error("debe fallar si db03 no responde")
	}
}

// TestAlmacenMongo corre contra un MongoDB real con MONGO_URL_PRUEBAS
// (mongodb://localhost:27017); en GitHub Actions lo levanta el workflow.
func TestAlmacenMongo(t *testing.T) {
	url := os.Getenv("MONGO_URL_PRUEBAS")
	if url == "" {
		t.Skip("sin MONGO_URL_PRUEBAS")
	}
	cliente, err := mongo.Connect(options.Client().ApplyURI(url).SetServerSelectionTimeout(5 * time.Second))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	db := cliente.Database("ms03_pruebas_" + time.Now().Format("150405.000000")[7:])
	t.Cleanup(func() { _ = db.Drop(ctx); _ = cliente.Disconnect(ctx) })
	a := series.NuevoAlmacenMongo(db)
	if err := a.CrearIndices(ctx); err != nil {
		t.Fatal(err)
	}
	if _, hay, err := a.Ultima(ctx, "AAPL"); err != nil || hay {
		t.Fatalf("vacío: %v %v", hay, err)
	}
	d1 := time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC)
	barra := func(h time.Time, cierre string) historico.Barra {
		c := decimal.RequireFromString(cierre)
		return historico.Barra{Hora: h, Apertura: c, Maximo: c, Minimo: c, Cierre: c, Volumen: 7}
	}
	if err := a.Guardar(ctx, "AAPL", []historico.Barra{barra(d1, "228.41"), barra(d1.Add(24*time.Hour), "229.10")}); err != nil {
		t.Fatal(err)
	}
	// Reemplazar la última barra (el día en curso cambia) no la duplica.
	if err := a.Guardar(ctx, "AAPL", []historico.Barra{barra(d1.Add(24*time.Hour), "230.0000001")}); err != nil {
		t.Fatal(err)
	}
	if err := a.Guardar(ctx, "AAPL", nil); err != nil {
		t.Fatal(err)
	}
	ultima, hay, err := a.Ultima(ctx, "AAPL")
	if err != nil || !hay || !ultima.Equal(d1.Add(24*time.Hour)) {
		t.Fatalf("última: %v %v %v", ultima, hay, err)
	}
	barras, err := a.Leer(ctx, "AAPL", d1)
	if err != nil {
		t.Fatal(err)
	}
	if len(barras) != 2 || barras[0].Cierre.String() != "228.41" || barras[1].Cierre.String() != "230.0000001" {
		t.Fatalf("barras: %+v", barras)
	}
	if otras, _ := a.Leer(ctx, "MSFT", d1); len(otras) != 0 {
		t.Error("otro ticker no debe traer barras")
	}
}
