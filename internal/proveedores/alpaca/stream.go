package alpaca

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/ticks"
)

// URLs del streaming de datos de mercado (wss://…/v2/{feed}).
const (
	URLStreamPorDefecto = "wss://stream.data.alpaca.markets"
	URLStreamSandbox    = "wss://stream.data.sandbox.alpaca.markets"
)

const (
	// limiteMensaje: Alpaca agrupa varios eventos por mensaje; el límite por
	// defecto de la librería (32 KiB) se queda corto en una ráfaga.
	limiteMensaje = 1 << 20
	// tiempoSaludo acota la conexión y la autenticación.
	tiempoSaludo = 10 * time.Second
	// tiempoEscritura acota cada suscripción.
	tiempoEscritura = 5 * time.Second
)

// codigosFatales son los errores del streaming que obligan a reconectar
// (autenticación, límite de conexiones, error interno). El resto, p. ej. 405
// (límite de símbolos) o 410 (acción inválida), se trata como aviso.
var codigosFatales = map[int]bool{401: true, 402: true, 403: true, 404: true, 406: true, 407: true, 500: true}

// ErrStreamCerrado: el proveedor cerró la conexión.
var ErrStreamCerrado = errors.New("alpaca: el streaming cerró la conexión")

// URLStreamPara deduce el streaming del mismo entorno que la API de datos.
func URLStreamPara(urlDatos string) string {
	if strings.Contains(strings.ToLower(urlDatos), ".sandbox.") {
		return URLStreamSandbox
	}
	return URLStreamPorDefecto
}

// Conectar implementa ticks.Proveedor: abre wss://…/v2/{feed} y se autentica.
//
// Con OAuth2 el token va en la cabecera Authorization: Bearer (verificado el
// 08-nov contra el sandbox; el mensaje {"action":"auth"} con el token o con el
// client_id responde 402). Con llaves de la Trading API se usa ese mensaje.
func (p *Proveedor) Conectar(ctx context.Context) (ticks.Sesion, error) {
	cabeceras := http.Header{}
	var auth map[string]string
	switch p.Autenticacion() {
	case "oauth2":
		token, err := p.token.obtener(ctx)
		if err != nil {
			return nil, err
		}
		cabeceras.Set("Authorization", "Bearer "+token)
	case "ninguna":
		return nil, ErrSinCredenciales
	default:
		auth = map[string]string{"action": "auth", "key": p.cfg.KeyID, "secret": p.cfg.SecretKey}
	}

	sctx, cancelar := context.WithTimeout(ctx, tiempoSaludo)
	defer cancelar()
	direccion := p.cfg.URLStream + "/v2/" + p.cfg.FeedStream
	conn, resp, err := websocket.Dial(sctx, direccion, &websocket.DialOptions{HTTPHeader: cabeceras})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized && p.token != nil {
			p.token.invalidar()
		}
		return nil, fmt.Errorf("alpaca: abrir streaming %s: %w", direccion, err)
	}
	conn.SetReadLimit(limiteMensaje)
	s := &sesion{conn: conn, fuente: "alpaca-" + p.cfg.FeedStream}
	if err := s.saludar(sctx, auth); err != nil {
		if p.token != nil {
			p.token.invalidar()
		}
		s.Cerrar()
		return nil, err
	}
	return s, nil
}

// sesion es una conexión abierta con el streaming de Alpaca.
type sesion struct {
	conn   *websocket.Conn
	fuente string
}

// mensaje reúne los campos de todos los mensajes que se usan. Alpaca usa
// claves de una letra que solo difieren en mayúsculas (T/t, S/s); el decoder
// de Go prefiere la coincidencia exacta, así que cada una cae en su campo.
type mensaje struct {
	Tipo    string          `json:"T"`
	Simbolo string          `json:"S"`
	Precio  decimal.Decimal `json:"p"`
	Tamano  decimal.Decimal `json:"s"`
	Bid     decimal.Decimal `json:"bp"`
	Ask     decimal.Decimal `json:"ap"`
	Hora    time.Time       `json:"t"`
	Codigo  int             `json:"code"`
	Texto   string          `json:"msg"`
}

// saludar espera "connected", envía la autenticación por mensaje si hace
// falta y espera "authenticated".
func (s *sesion) saludar(ctx context.Context, auth map[string]string) error {
	enviada := false
	for {
		lote, err := s.leerLote(ctx)
		if err != nil {
			return fmt.Errorf("alpaca: autenticar streaming: %w", err)
		}
		for _, m := range lote {
			switch {
			case m.Tipo == "error":
				return fmt.Errorf("alpaca: autenticar streaming: %d %s", m.Codigo, m.Texto)
			case m.Tipo == "success" && m.Texto == "authenticated":
				return nil
			case m.Tipo == "success" && m.Texto == "connected" && auth != nil && !enviada:
				if err := s.escribir(ctx, auth); err != nil {
					return err
				}
				enviada = true
			}
		}
	}
}

// Suscribir implementa ticks.Sesion: trades y ofertas de cada ticker.
func (s *sesion) Suscribir(ctx context.Context, alta, baja []string) error {
	wctx, cancelar := context.WithTimeout(ctx, tiempoEscritura)
	defer cancelar()
	if len(baja) > 0 {
		if err := s.escribir(wctx, map[string]any{"action": "unsubscribe", "trades": baja, "quotes": baja}); err != nil {
			return err
		}
	}
	if len(alta) > 0 {
		return s.escribir(wctx, map[string]any{"action": "subscribe", "trades": alta, "quotes": alta})
	}
	return nil
}

// Leer implementa ticks.Sesion.
func (s *sesion) Leer(ctx context.Context) ([]ticks.Evento, error) {
	lote, err := s.leerLote(ctx)
	if err != nil {
		return nil, err
	}
	eventos := make([]ticks.Evento, 0, len(lote))
	for _, m := range lote {
		switch m.Tipo {
		case "t":
			eventos = append(eventos, ticks.Evento{
				Tipo: ticks.Trade, Ticker: m.Simbolo, Precio: m.Precio, Tamano: m.Tamano, En: m.Hora, Fuente: s.fuente,
			})
		case "q":
			eventos = append(eventos, ticks.Evento{
				Tipo: ticks.Oferta, Ticker: m.Simbolo, Bid: m.Bid, Ask: m.Ask, En: m.Hora, Fuente: s.fuente,
			})
		case "error":
			if codigosFatales[m.Codigo] {
				return eventos, fmt.Errorf("alpaca: streaming: %d %s", m.Codigo, m.Texto)
			}
			return eventos, &ticks.AvisoError{Codigo: m.Codigo, Mensaje: m.Texto}
		}
		// "subscription", "success" y las correcciones se ignoran.
	}
	return eventos, nil
}

// Cerrar implementa ticks.Sesion.
func (s *sesion) Cerrar() {
	_ = s.conn.Close(websocket.StatusNormalClosure, "")
}

func (s *sesion) leerLote(ctx context.Context) ([]mensaje, error) {
	_, datos, err := s.conn.Read(ctx)
	if err != nil {
		if websocket.CloseStatus(err) != -1 {
			return nil, fmt.Errorf("%w: %w", ErrStreamCerrado, err)
		}
		return nil, fmt.Errorf("alpaca: leer streaming: %w", err)
	}
	var lote []mensaje
	if err := json.Unmarshal(datos, &lote); err != nil {
		return nil, fmt.Errorf("alpaca: mensaje de streaming ilegible: %w", err)
	}
	return lote, nil
}

func (s *sesion) escribir(ctx context.Context, v any) error {
	datos, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := s.conn.Write(ctx, websocket.MessageText, datos); err != nil {
		return fmt.Errorf("alpaca: escribir en el streaming: %w", err)
	}
	return nil
}
