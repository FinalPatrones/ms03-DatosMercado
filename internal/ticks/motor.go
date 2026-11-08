package ticks

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sort"
	"sync"
	"time"
)

// Config del motor de streaming.
type Config struct {
	// Fijos son tickers que se escuchan siempre, haya o no suscriptores.
	Fijos []string
	// MaxTickers es el tope de símbolos de la sesión (IEX gratis: 30).
	MaxTickers int
	// IntervaloPublicacion: cada cuánto se publican los ticks acumulados.
	IntervaloPublicacion time.Duration
	// IntervaloDemanda: cada cuánto se revisan los canales con suscriptores.
	IntervaloDemanda time.Duration
	// EsperaMinima y EsperaMaxima acotan la espera exponencial al reconectar.
	EsperaMinima time.Duration
	EsperaMaxima time.Duration
}

// ConfigPorDefecto: 30 símbolos, publicación cada 250 ms, demanda cada 2 s y
// reconexión entre 1 s y 1 min.
func ConfigPorDefecto() Config {
	return Config{
		MaxTickers:           30,
		IntervaloPublicacion: 250 * time.Millisecond,
		IntervaloDemanda:     2 * time.Second,
		EsperaMinima:         time.Second,
		EsperaMaxima:         time.Minute,
	}
}

// Estado del streaming, para /salud y los logs.
type Estado struct {
	Conectado    bool       `json:"conectado"`
	Suscritos    []string   `json:"suscritos"`
	UltimoEvento *time.Time `json:"ultimoEvento"`
	Reconexiones int        `json:"reconexiones"`
	UltimoError  string     `json:"ultimoError,omitempty"`
}

// Motor mantiene la sesión con el proveedor, sigue la demanda y publica.
type Motor struct {
	proveedor  Proveedor
	publicador Publicador
	demanda    Demanda
	cfg        Config
	log        *slog.Logger
	agregador  *Agregador

	mu        sync.Mutex
	estado    Estado
	suscritos map[string]bool
	avisados  int // último exceso de MaxTickers avisado, para no repetir el log
}

// NuevoMotor arma el motor; log nil descarta los mensajes.
func NuevoMotor(p Proveedor, pub Publicador, d Demanda, cfg Config, log *slog.Logger) *Motor {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	porDefecto := ConfigPorDefecto()
	if cfg.MaxTickers <= 0 {
		cfg.MaxTickers = porDefecto.MaxTickers
	}
	if cfg.IntervaloPublicacion <= 0 {
		cfg.IntervaloPublicacion = porDefecto.IntervaloPublicacion
	}
	if cfg.IntervaloDemanda <= 0 {
		cfg.IntervaloDemanda = porDefecto.IntervaloDemanda
	}
	if cfg.EsperaMinima <= 0 {
		cfg.EsperaMinima = porDefecto.EsperaMinima
	}
	if cfg.EsperaMaxima < cfg.EsperaMinima {
		cfg.EsperaMaxima = cfg.EsperaMinima
	}
	return &Motor{
		proveedor: p, publicador: pub, demanda: d, cfg: cfg, log: log,
		agregador: NuevoAgregador(), suscritos: map[string]bool{},
	}
}

// Estado devuelve una copia del estado actual.
func (m *Motor) Estado() Estado {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.estado
	e.Suscritos = append([]string{}, m.estado.Suscritos...)
	return e
}

// Ejecutar corre hasta que se cancele ctx: publica en segundo plano y
// reconecta la sesión con espera exponencial cada vez que se cae.
func (m *Motor) Ejecutar(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		m.publicarPeriodicamente(ctx)
	}()

	espera := m.cfg.EsperaMinima
	for ctx.Err() == nil {
		inicio := time.Now()
		err := m.sesion(ctx)
		if ctx.Err() != nil {
			break
		}
		m.registrarError(err)
		// Una sesión que duró un rato no cuenta como fallo seguido.
		if time.Since(inicio) > 2*m.cfg.EsperaMaxima {
			espera = m.cfg.EsperaMinima
		}
		m.log.Warn("streaming desconectado; se reintenta", "error", err, "espera", espera)
		select {
		case <-ctx.Done():
		case <-time.After(espera):
		}
		espera = min(espera*2, m.cfg.EsperaMaxima)
	}
	wg.Wait()
}

// sesion abre una conexión, la mantiene suscrita a la demanda y lee hasta que
// falla. Devuelve el motivo de la caída.
func (m *Motor) sesion(ctx context.Context) error {
	s, err := m.proveedor.Conectar(ctx)
	if err != nil {
		return err
	}
	defer s.Cerrar()
	m.marcarConexion(true)
	defer m.marcarConexion(false)
	m.log.Info("streaming conectado")

	sctx, cancelar := context.WithCancel(ctx)
	defer cancelar()
	errDemanda := make(chan error, 1)
	go func() {
		err := m.seguirDemanda(sctx, s)
		errDemanda <- err
		if err != nil {
			cancelar()
		}
	}()

	for {
		eventos, err := s.Leer(sctx)
		if err != nil {
			var aviso *AvisoError
			if errors.As(err, &aviso) && sctx.Err() == nil {
				m.log.Warn("aviso del proveedor de streaming", "codigo", aviso.Codigo, "mensaje", aviso.Mensaje)
				continue
			}
			cancelar()
			if errD := <-errDemanda; errD != nil {
				return errD
			}
			return err
		}
		for _, e := range eventos {
			m.agregador.Aplicar(e)
		}
		if len(eventos) > 0 {
			m.marcarEvento(eventos[len(eventos)-1].En)
		}
	}
}

func (m *Motor) seguirDemanda(ctx context.Context, s Sesion) error {
	reloj := time.NewTicker(m.cfg.IntervaloDemanda)
	defer reloj.Stop()
	for {
		if err := m.sincronizar(ctx, s); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-reloj.C:
		}
	}
}

// sincronizar compara lo que se escucha con lo deseado y suscribe la
// diferencia. Si la demanda no responde (db04 caído) se conserva lo actual.
func (m *Motor) sincronizar(ctx context.Context, s Sesion) error {
	pedidos, err := m.demanda.Tickers(ctx)
	if err != nil {
		if ctx.Err() == nil {
			m.log.Warn("no se pudo leer la demanda de ticks; se conservan las suscripciones", "error", err)
		}
		return nil
	}
	deseados := m.deseados(pedidos)

	m.mu.Lock()
	var alta, baja []string
	for t := range deseados {
		if !m.suscritos[t] {
			alta = append(alta, t)
		}
	}
	for t := range m.suscritos {
		if !deseados[t] {
			baja = append(baja, t)
		}
	}
	m.mu.Unlock()
	if len(alta) == 0 && len(baja) == 0 {
		return nil
	}
	sort.Strings(alta)
	sort.Strings(baja)
	if err := s.Suscribir(ctx, alta, baja); err != nil {
		return err
	}
	m.agregador.Olvidar(baja)

	m.mu.Lock()
	for _, t := range alta {
		m.suscritos[t] = true
	}
	for _, t := range baja {
		delete(m.suscritos, t)
	}
	m.estado.Suscritos = ordenados(m.suscritos)
	m.mu.Unlock()
	m.log.Info("suscripciones de streaming", "alta", alta, "baja", baja, "total", len(deseados))
	return nil
}

// deseados = fijos ∪ pedidos válidos, con los fijos primero y hasta MaxTickers.
func (m *Motor) deseados(pedidos []string) map[string]bool {
	lista := make([]string, 0, len(m.cfg.Fijos)+len(pedidos))
	vistos := map[string]bool{}
	agregar := func(crudos []string, ordenar bool) {
		validos := make([]string, 0, len(crudos))
		for _, c := range crudos {
			if t, err := NormalizarTicker(c); err == nil && !vistos[t] {
				vistos[t] = true
				validos = append(validos, t)
			}
		}
		if ordenar {
			sort.Strings(validos)
		}
		lista = append(lista, validos...)
	}
	agregar(m.cfg.Fijos, false)
	agregar(pedidos, true)

	if len(lista) > m.cfg.MaxTickers {
		if m.avisados != len(lista) {
			m.log.Warn("hay más tickers pedidos que el máximo de la sesión; se descartan los últimos",
				"pedidos", len(lista), "maximo", m.cfg.MaxTickers)
			m.avisados = len(lista)
		}
		lista = lista[:m.cfg.MaxTickers]
	}
	salida := make(map[string]bool, len(lista))
	for _, t := range lista {
		salida[t] = true
	}
	return salida
}

func (m *Motor) publicarPeriodicamente(ctx context.Context) {
	reloj := time.NewTicker(m.cfg.IntervaloPublicacion)
	defer reloj.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-reloj.C:
			m.publicar(ctx)
		}
	}
}

func (m *Motor) publicar(ctx context.Context) {
	ticks := m.agregador.Vaciar()
	if len(ticks) == 0 {
		return
	}
	if err := m.publicador.Publicar(ctx, ticks); err != nil && ctx.Err() == nil {
		m.log.Warn("no se pudieron publicar los ticks", "error", err, "cantidad", len(ticks))
	}
}

func (m *Motor) marcarConexion(conectado bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.estado.Conectado = conectado
	if conectado {
		m.estado.UltimoError = ""
		return
	}
	// La sesión nueva empieza sin suscripciones: se vuelven a pedir todas.
	m.suscritos = map[string]bool{}
	m.estado.Suscritos = nil
}

func (m *Motor) marcarEvento(en time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.estado.UltimoEvento = &en
}

func (m *Motor) registrarError(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.estado.Reconexiones++
	if err != nil {
		m.estado.UltimoError = err.Error()
	}
}

func ordenados(conjunto map[string]bool) []string {
	salida := make([]string, 0, len(conjunto))
	for t := range conjunto {
		salida = append(salida, t)
	}
	sort.Strings(salida)
	return salida
}
