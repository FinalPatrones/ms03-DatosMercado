package alpaca

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	// margenToken: el token se renueva un poco antes de vencer.
	margenToken = 60 * time.Second
	// esperaToken: el token se pide con su propio plazo, independiente del de la
	// consulta (2 s). En frío authx puede tardar más, y así el token queda
	// guardado para la siguiente consulta aunque la actual se corte.
	esperaToken = 5 * time.Second
)

// tokenOAuth obtiene y guarda el token de Alpaca con OAuth2 client credentials
// (las mismas credenciales de Broker API que usa ms05). Nunca escribe en el log
// el token ni el secreto.
type tokenOAuth struct {
	url     string
	id      string
	secreto string
	cliente *http.Client
	ahora   func() time.Time

	mu    sync.Mutex
	token string
	vence time.Time
}

// urlToken: si ALPACA_AUTH_URL no trae ruta se usa /v1/oauth2/token.
func urlToken(base string) string {
	base = strings.TrimRight(base, "/")
	if u, err := url.Parse(base); err == nil && (u.Path == "" || u.Path == "/") {
		return base + "/v1/oauth2/token"
	}
	return base
}

// obtener devuelve un token vigente. Con forzar pide uno nuevo aunque el actual
// no haya vencido (p. ej. tras un 401). El mutex hace que las peticiones
// simultáneas compartan una sola renovación.
func (t *tokenOAuth) obtener(ctx context.Context, forzar bool) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !forzar && t.token != "" && t.ahora().Before(t.vence.Add(-margenToken)) {
		return t.token, nil
	}

	ctx, cancelar := context.WithTimeout(context.WithoutCancel(ctx), esperaToken)
	defer cancelar()

	formulario := url.Values{}
	formulario.Set("grant_type", "client_credentials")
	formulario.Set("client_id", t.id)
	formulario.Set("client_secret", t.secreto)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url, strings.NewReader(formulario.Encode()))
	if err != nil {
		return "", fmt.Errorf("alpaca: armar petición de token: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := t.cliente.Do(req)
	if err != nil {
		return "", fmt.Errorf("alpaca: sin respuesta del servidor de tokens: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("alpaca: el servidor de tokens respondió %d", resp.StatusCode)
	}
	var cuerpo struct {
		AccessToken string  `json:"access_token"`
		ExpiresIn   float64 `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&cuerpo); err != nil || cuerpo.AccessToken == "" {
		return "", fmt.Errorf("alpaca: respuesta de token sin access_token")
	}
	t.token = cuerpo.AccessToken
	t.vence = t.ahora().Add(time.Duration(cuerpo.ExpiresIn * float64(time.Second)))
	return t.token, nil
}
