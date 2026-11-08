package ticks

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"
)

// Dobles de prueba de los puertos.

type sesionDoble struct {
	eventos chan []Evento
	errores chan error

	mu           sync.Mutex
	suscripcion  [][2][]string
	cerrada      bool
	errSuscribir error
}

func nuevaSesionDoble() *sesionDoble {
	return &sesionDoble{eventos: make(chan []Evento, 10), errores: make(chan error, 10)}
}

func (s *sesionDoble) Suscribir(_ context.Context, alta, baja []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.errSuscribir != nil {
		return s.errSuscribir
	}
	s.suscripcion = append(s.suscripcion, [2][]string{alta, baja})
	return nil
}

func (s *sesionDoble) Leer(ctx context.Context) ([]Evento, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case e := <-s.eventos:
		return e, nil
	case err := <-s.errores:
		return nil, err
	}
}

func (s *sesionDoble) Cerrar() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cerrada = true
}

func (s *sesionDoble) suscripciones() [][2][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][2][]string(nil), s.suscripcion...)
}

type proveedorDoble struct {
	mu       sync.Mutex
	sesiones []*sesionDoble
	fallos   int // las primeras conexiones fallan
	intentos int
}

func (p *proveedorDoble) Conectar(context.Context) (Sesion, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.intentos++
	if p.intentos <= p.fallos {
		return nil, errors.New("sin red")
	}
	s := nuevaSesionDoble()
	p.sesiones = append(p.sesiones, s)
	return s, nil
}

func (p *proveedorDoble) sesion(i int) *sesionDoble {
	p.mu.Lock()
	defer p.mu.Unlock()
	if i < len(p.sesiones) {
		return p.sesiones[i]
	}
	return nil
}

type publicadorDoble struct {
	mu    sync.Mutex
	ticks []Tick
	err   error
}

func (p *publicadorDoble) Publicar(_ context.Context, ticks []Tick) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ticks = append(p.ticks, ticks...)
	return p.err
}

func (p *publicadorDoble) publicados() []Tick {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]Tick(nil), p.ticks...)
}

type demandaDoble struct {
	mu      sync.Mutex
	tickers []string
	err     error
}

func (d *demandaDoble) Tickers(context.Context) ([]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.tickers...), d.err
}

func (d *demandaDoble) fijar(tickers []string, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.tickers, d.err = tickers, err
}

func configRapida() Config {
	return Config{
		MaxTickers: 3, IntervaloPublicacion: 5 * time.Millisecond, IntervaloDemanda: 5 * time.Millisecond,
		EsperaMinima: 5 * time.Millisecond, EsperaMaxima: 20 * time.Millisecond,
	}
}

func esperar(t *testing.T, descripcion string, cond func() bool) {
	t.Helper()
	limite := time.Now().Add(2 * time.Second)
	for time.Now().Before(limite) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("no se cumplió: %s", descripcion)
}

func correr(t *testing.T, m *Motor) (parar func()) {
	t.Helper()
	ctx, cancelar := context.WithCancel(context.Background())
	listo := make(chan struct{})
	go func() {
		m.Ejecutar(ctx)
		close(listo)
	}()
	return func() {
		cancelar()
		select {
		case <-listo:
		case <-time.After(2 * time.Second):
			t.Fatal("el motor no se detuvo")
		}
	}
}

func TestMotorSigueLaDemandaYPublica(t *testing.T) {
	prov, pub := &proveedorDoble{}, &publicadorDoble{}
	dem := &demandaDoble{tickers: []string{"msft", "AAPL", "no-valido"}}
	cfg := configRapida()
	cfg.Fijos = []string{"SPY"}
	m := NuevoMotor(prov, pub, dem, cfg, nil)
	parar := correr(t, m)
	defer parar()

	esperar(t, "sesión con suscripción", func() bool { return prov.sesion(0) != nil && len(prov.sesion(0).suscripciones()) == 1 })
	s := prov.sesion(0)
	if got := s.suscripciones()[0]; !reflect.DeepEqual(got[0], []string{"AAPL", "MSFT", "SPY"}) || len(got[1]) != 0 {
		t.Fatalf("suscripción inicial: %v", got)
	}
	if e := m.Estado(); !e.Conectado || !reflect.DeepEqual(e.Suscritos, []string{"AAPL", "MSFT", "SPY"}) {
		t.Fatalf("estado: %+v", e)
	}

	s.eventos <- []Evento{{Tipo: Trade, Ticker: "AAPL", Precio: d("189.42"), En: t0}}
	esperar(t, "tick publicado", func() bool { return len(pub.publicados()) == 1 })
	if got := pub.publicados()[0]; got.Ticker != "AAPL" || !got.Precio.Equal(d("189.42")) {
		t.Fatalf("tick: %+v", got)
	}
	if e := m.Estado(); e.UltimoEvento == nil || !e.UltimoEvento.Equal(t0) {
		t.Fatalf("último evento: %+v", e)
	}

	// MSFT deja de escucharse y entra TSLA.
	dem.fijar([]string{"AAPL", "TSLA"}, nil)
	esperar(t, "segunda suscripción", func() bool { return len(s.suscripciones()) == 2 })
	if got := s.suscripciones()[1]; !reflect.DeepEqual(got[0], []string{"TSLA"}) || !reflect.DeepEqual(got[1], []string{"MSFT"}) {
		t.Fatalf("cambio de suscripción: %v", got)
	}
}

func TestMotorRespetaElMaximoDeTickers(t *testing.T) {
	prov := &proveedorDoble{}
	dem := &demandaDoble{tickers: []string{"E", "D", "C", "B", "A"}}
	cfg := configRapida()
	cfg.Fijos = []string{"Z"}
	m := NuevoMotor(prov, &publicadorDoble{}, dem, cfg, nil)
	parar := correr(t, m)
	defer parar()
	esperar(t, "suscripción", func() bool { return prov.sesion(0) != nil && len(prov.sesion(0).suscripciones()) == 1 })
	// El fijo va primero; luego los pedidos en orden alfabético.
	if got := prov.sesion(0).suscripciones()[0][0]; !reflect.DeepEqual(got, []string{"A", "B", "Z"}) {
		t.Fatalf("suscritos: %v", got)
	}
}

func TestMotorReconectaYVuelveASuscribir(t *testing.T) {
	prov := &proveedorDoble{fallos: 2}
	dem := &demandaDoble{tickers: []string{"AAPL"}}
	m := NuevoMotor(prov, &publicadorDoble{}, dem, configRapida(), nil)
	parar := correr(t, m)
	defer parar()

	esperar(t, "primera sesión", func() bool { return prov.sesion(0) != nil && len(prov.sesion(0).suscripciones()) == 1 })
	if e := m.Estado(); e.Reconexiones != 2 {
		t.Fatalf("reconexiones tras dos fallos: %+v", e)
	}
	// Un aviso no tumba la sesión; un error sí.
	prov.sesion(0).errores <- &AvisoError{Codigo: 405, Mensaje: "symbol limit exceeded"}
	prov.sesion(0).errores <- errors.New("conexión perdida")
	esperar(t, "segunda sesión suscrita", func() bool { return prov.sesion(1) != nil && len(prov.sesion(1).suscripciones()) == 1 })
	if got := prov.sesion(1).suscripciones()[0][0]; !reflect.DeepEqual(got, []string{"AAPL"}) {
		t.Fatalf("resuscripción: %v", got)
	}
	esperar(t, "primera sesión cerrada", func() bool {
		s := prov.sesion(0)
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.cerrada
	})
	if e := m.Estado(); e.UltimoError != "" || !e.Conectado {
		t.Fatalf("estado tras reconectar: %+v", e)
	}
}

func TestMotorConservaSuscripcionesSiLaDemandaFallaYReconectaSiSuscribirFalla(t *testing.T) {
	prov := &proveedorDoble{}
	dem := &demandaDoble{tickers: []string{"AAPL"}}
	pub := &publicadorDoble{err: errors.New("redis caído")}
	m := NuevoMotor(prov, pub, dem, configRapida(), nil)
	parar := correr(t, m)
	defer parar()

	esperar(t, "suscripción", func() bool { return prov.sesion(0) != nil && len(prov.sesion(0).suscripciones()) == 1 })
	dem.fijar(nil, errors.New("redis caído"))
	time.Sleep(30 * time.Millisecond)
	if got := m.Estado().Suscritos; !reflect.DeepEqual(got, []string{"AAPL"}) {
		t.Fatalf("con la demanda caída se conservan: %v", got)
	}
	// Un error al publicar solo se registra.
	prov.sesion(0).eventos <- []Evento{{Tipo: Trade, Ticker: "AAPL", Precio: d("1"), En: t0}}
	esperar(t, "intento de publicación", func() bool { return len(pub.publicados()) == 1 })

	// Si suscribir falla, la sesión se reinicia.
	s := prov.sesion(0)
	s.mu.Lock()
	s.errSuscribir = errors.New("escritura rota")
	s.mu.Unlock()
	dem.fijar([]string{"MSFT"}, nil)
	esperar(t, "nueva sesión", func() bool { return prov.sesion(1) != nil })
	esperar(t, "error registrado", func() bool { return m.Estado().Reconexiones >= 1 })
}

func TestNuevoMotorCompletaLaConfig(t *testing.T) {
	m := NuevoMotor(&proveedorDoble{}, &publicadorDoble{}, &demandaDoble{}, Config{EsperaMaxima: -1}, nil)
	if m.cfg.MaxTickers != 30 || m.cfg.IntervaloPublicacion != 250*time.Millisecond ||
		m.cfg.IntervaloDemanda != 2*time.Second || m.cfg.EsperaMinima != time.Second || m.cfg.EsperaMaxima != time.Second {
		t.Fatalf("config: %+v", m.cfg)
	}
}
