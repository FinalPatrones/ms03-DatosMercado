package alpaca

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// URLAuthPorDefecto es el servidor de tokens OAuth2 de Alpaca (producción).
// En el sandbox es https://authx.sandbox.alpaca.markets.
const URLAuthPorDefecto = "https://authx.alpaca.markets"

// margenRenovacion: el token se renueva un poco antes de vencer para que no
// expire en medio de una consulta.
const margenRenovacion = time.Minute

// esperaToken: el token se pide con su propio plazo, independiente del de la
// consulta (2 s). En frío authx puede tardar más de 2 s; así el token queda
// guardado para la siguiente consulta aunque la actual se corte.
const esperaToken = 5 * time.Second

// fuenteToken obtiene y guarda el token OAuth2 (client credentials) de la
// Broker API. Alpaca lo emite por 15 min; se reutiliza hasta poco antes de
// vencer en lugar de pedir uno por consulta.
type fuenteToken struct {
	url          string
	clientID     string
	clientSecret string
	cliente      *http.Client
	ahora        func() time.Time

	mu    sync.Mutex
	token string
	vence time.Time
}

type respuestaToken struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int64  `json:"expires_in"`
	TokenType   string `json:"token_type"`
}

// obtener devuelve un token vigente; si no hay, lo pide al servidor de Alpaca.
// El candado evita que varias consultas simultáneas pidan tokens a la vez.
func (f *fuenteToken) obtener(ctx context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.token != "" && f.ahora().Before(f.vence.Add(-margenRenovacion)) {
		return f.token, nil
	}

	ctx, cancelar := context.WithTimeout(context.WithoutCancel(ctx), esperaToken)
	defer cancelar()

	formulario := url.Values{}
	formulario.Set("grant_type", "client_credentials")
	formulario.Set("client_id", f.clientID)
	formulario.Set("client_secret", f.clientSecret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.url+"/v1/oauth2/token",
		strings.NewReader(formulario.Encode()))
	if err != nil {
		return "", fmt.Errorf("alpaca: armar petición de token: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := f.cliente.Do(req)
	if err != nil {
		return "", fmt.Errorf("alpaca: pedir token: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		cuerpo, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return "", fmt.Errorf("alpaca: el servidor de tokens respondió %d: %s",
			resp.StatusCode, strings.TrimSpace(string(cuerpo)))
	}

	var r respuestaToken
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return "", fmt.Errorf("alpaca: token ilegible: %w", err)
	}
	if r.AccessToken == "" || !strings.EqualFold(r.TokenType, "bearer") {
		return "", fmt.Errorf("alpaca: token sin access_token o de tipo %q", r.TokenType)
	}
	f.token = r.AccessToken
	f.vence = f.ahora().Add(time.Duration(r.ExpiresIn) * time.Second)
	return f.token, nil
}

// invalidar descarta el token guardado (p. ej. después de un 401).
func (f *fuenteToken) invalidar() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.token = ""
}
