package alpaca_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/proveedores/alpaca"
	"github.com/FinalPatrones/ms03-DatosMercado/internal/ticks"
)

// streamFalso imita wss://stream.data…/v2/{feed}: saluda, autentica (Bearer o
// mensaje auth) y, al suscribir, responde con lo que diga alSuscribir.
type streamFalso struct {
	t           *testing.T
	tokens      atomic.Int32
	modo        string // "bearer" o "mensaje"
	authFalla   bool
	alSuscribir []string
	recibidos   chan map[string]any
	ruta        atomic.Value
}

func (f *streamFalso) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1/oauth2/token" {
		n := f.tokens.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": fmt.Sprintf("tk%d", n), "expires_in": 900,
			"token_type": "bearer"})
		return
	}
	f.ruta.Store(r.URL.Path)
	if f.modo == "bearer" && !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer tk") {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		f.t.Error(err)
		return
	}
	defer func() { _ = c.CloseNow() }()
	ctx := r.Context()
	escribir := func(s string) { _ = c.Write(ctx, websocket.MessageText, []byte(s)) }
	escribir(`[{"T":"success","msg":"connected"}]`)
	if f.modo == "mensaje" {
		_, datos, err := c.Read(ctx)
		if err != nil {
			return
		}
		var auth map[string]string
		_ = json.Unmarshal(datos, &auth)
		if auth["action"] != "auth" || auth["key"] != "llave" || auth["secret"] != "secreto" {
			f.t.Errorf("auth: %v", auth)
		}
	}
	if f.authFalla {
		escribir(`[{"T":"error","code":402,"msg":"auth failed"}]`)
		return
	}
	escribir(`[{"T":"success","msg":"authenticated"}]`)
	for {
		_, datos, err := c.Read(ctx)
		if err != nil {
			return
		}
		var m map[string]any
		_ = json.Unmarshal(datos, &m)
		f.recibidos <- m
		if m["action"] == "subscribe" {
			for _, s := range f.alSuscribir {
				escribir(s)
			}
		}
	}
}

func nuevoStreamFalso(t *testing.T, modo string, cfg alpaca.Config) (*streamFalso, *alpaca.Proveedor) {
	t.Helper()
	f := &streamFalso{t: t, modo: modo, recibidos: make(chan map[string]any, 10)}
	s := httptest.NewServer(f)
	t.Cleanup(s.Close)
	cfg.URLBase, cfg.URLAuth = s.URL, s.URL
	cfg.URLStream = "ws" + strings.TrimPrefix(s.URL, "http")
	return f, alpaca.Nuevo(cfg)
}

func recibir(t *testing.T, f *streamFalso) map[string]any {
	t.Helper()
	select {
	case m := <-f.recibidos:
		return m
	case <-time.After(2 * time.Second):
		t.Fatal("el servidor no recibió el mensaje")
		return nil
	}
}

func TestStreamOAuthSuscribeYTraduce(t *testing.T) {
	f, p := nuevoStreamFalso(t, "bearer", alpaca.Config{ClientID: "c", ClientSecret: "s", Feed: "iex", FeedStream: "test"})
	f.alSuscribir = []string{
		`[{"T":"subscription","trades":["AAPL"],"quotes":["AAPL"]}]`,
		`[{"T":"q","S":"AAPL","bx":"V","bp":189.40,"bs":2,"ax":"V","ap":189.45,"as":1,"t":"2026-11-09T15:00:00.1Z"},` +
			`{"T":"t","S":"AAPL","i":7,"x":"V","p":189.42,"s":3,"c":["@"],"t":"2026-11-09T15:00:00.2Z","z":"C"}]`,
		`[{"T":"error","code":405,"msg":"symbol limit exceeded"}]`,
		`[{"T":"error","code":406,"msg":"connection limit exceeded"}]`,
	}
	ctx := context.Background()
	s, err := p.Conectar(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Cerrar()
	if ruta := f.ruta.Load(); ruta != "/v2/test" {
		t.Fatalf("ruta del feed: %v", ruta)
	}

	if err := s.Suscribir(ctx, []string{"AAPL"}, []string{"MSFT"}); err != nil {
		t.Fatal(err)
	}
	if m := recibir(t, f); m["action"] != "unsubscribe" {
		t.Fatalf("primero se da de baja: %v", m)
	}
	if m := recibir(t, f); m["action"] != "subscribe" || len(m["trades"].([]any)) != 1 || len(m["quotes"].([]any)) != 1 {
		t.Fatalf("suscripción: %v", m)
	}

	if ev, err := s.Leer(ctx); err != nil || len(ev) != 0 {
		t.Fatalf("la confirmación no trae eventos: %v %v", ev, err)
	}
	ev, err := s.Leer(ctx)
	if err != nil || len(ev) != 2 {
		t.Fatalf("eventos: %+v %v", ev, err)
	}
	oferta, trade := ev[0], ev[1]
	if oferta.Tipo != ticks.Oferta || oferta.Bid.String() != "189.4" || oferta.Ask.String() != "189.45" ||
		trade.Tipo != ticks.Trade || trade.Ticker != "AAPL" || trade.Precio.String() != "189.42" ||
		trade.Tamano.String() != "3" || trade.Fuente != "alpaca-test" || trade.En.Nanosecond() != 200_000_000 {
		t.Fatalf("traducción: %+v %+v", oferta, trade)
	}

	_, err = s.Leer(ctx)
	var aviso *ticks.AvisoError
	if !errors.As(err, &aviso) || aviso.Codigo != 405 {
		t.Fatalf("405 es un aviso: %v", err)
	}
	if _, err := s.Leer(ctx); err == nil || errors.As(err, new(*ticks.AvisoError)) {
		t.Fatalf("406 es fatal: %v", err)
	}
}

func TestStreamCerradoPorElServidor(t *testing.T) {
	f, p := nuevoStreamFalso(t, "bearer", alpaca.Config{ClientID: "c", ClientSecret: "s"})
	f.alSuscribir = []string{`no es json`}
	ctx := context.Background()
	s, err := p.Conectar(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Cerrar()
	_ = s.Suscribir(ctx, []string{"AAPL"}, nil)
	if _, err := s.Leer(ctx); err == nil || !strings.Contains(err.Error(), "ilegible") {
		t.Fatalf("mensaje ilegible: %v", err)
	}
	cctx, cancelar := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancelar()
	if _, err := s.Leer(cctx); err == nil {
		t.Fatal("con el contexto vencido debía fallar")
	}
}

func TestStreamConLlavesUsaMensajeAuth(t *testing.T) {
	_, p := nuevoStreamFalso(t, "mensaje", alpaca.Config{KeyID: "llave", SecretKey: "secreto"})
	s, err := p.Conectar(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Suscribir(context.Background(), nil, nil); err != nil {
		t.Fatal(err)
	}
	s.Cerrar()
}

func TestStreamAutenticacionFallida(t *testing.T) {
	f, p := nuevoStreamFalso(t, "bearer", alpaca.Config{ClientID: "c", ClientSecret: "s"})
	f.authFalla = true
	if _, err := p.Conectar(context.Background()); err == nil || !strings.Contains(err.Error(), "402") {
		t.Fatalf("error: %v", err)
	}
	// Al fallar se descarta el token: la siguiente conexión pide otro.
	_, _ = p.Conectar(context.Background())
	if n := f.tokens.Load(); n != 2 {
		t.Fatalf("tokens pedidos: %d", n)
	}
}

func TestStreamRechazaSinBearerYSinCredenciales(t *testing.T) {
	f, p := nuevoStreamFalso(t, "bearer", alpaca.Config{KeyID: "llave", SecretKey: "secreto"})
	if _, err := p.Conectar(context.Background()); err == nil {
		t.Fatal("sin Bearer el servidor responde 401")
	}
	_ = f
	_, sin := nuevoStreamFalso(t, "bearer", alpaca.Config{})
	if _, err := sin.Conectar(context.Background()); !errors.Is(err, alpaca.ErrSinCredenciales) {
		t.Fatalf("sin credenciales: %v", err)
	}
}

func TestURLStreamPara(t *testing.T) {
	if alpaca.URLStreamPara("https://data.sandbox.alpaca.markets") != alpaca.URLStreamSandbox ||
		alpaca.URLStreamPara("https://data.alpaca.markets") != alpaca.URLStreamPorDefecto {
		t.Fatal("URL del streaming según el entorno")
	}
}
