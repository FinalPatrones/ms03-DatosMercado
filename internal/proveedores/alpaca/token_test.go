package alpaca

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// servidorTokens responde el token "tok-N" (N = número de llamada) con la vigencia dada.
func servidorTokens(t *testing.T, expiraEn int, llamadas *atomic.Int32) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := llamadas.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/oauth2/token" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := r.ParseForm(); err != nil || r.PostForm.Get("grant_type") != "client_credentials" ||
			r.PostForm.Get("client_id") != "cliente" || r.PostForm.Get("client_secret") != "secreto" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"access_token":"tok-%d","expires_in":%d,"token_type":"Bearer"}`, n, expiraEn)
	}))
	t.Cleanup(s.Close)
	return s
}

func fuente(url string, reloj *time.Time) *fuenteToken {
	return &fuenteToken{
		url: url, clientID: "cliente", clientSecret: "secreto", cliente: http.DefaultClient,
		ahora: func() time.Time { return *reloj },
	}
}

func TestTokenSeReutilizaHastaPocoAntesDeVencer(t *testing.T) {
	var llamadas atomic.Int32
	s := servidorTokens(t, 900, &llamadas)
	reloj := time.Date(2026, 11, 2, 15, 0, 0, 0, time.UTC)
	f := fuente(s.URL, &reloj)

	primero, err := f.obtener(context.Background())
	if err != nil || primero != "tok-1" {
		t.Fatalf("primer token: %q %v", primero, err)
	}
	reloj = reloj.Add(13 * time.Minute) // faltan 2 min: sigue sirviendo
	if tok, _ := f.obtener(context.Background()); tok != "tok-1" || llamadas.Load() != 1 {
		t.Fatalf("debía reutilizar el token: %q, %d llamadas", tok, llamadas.Load())
	}
	reloj = reloj.Add(90 * time.Second) // falta menos de 1 min: se renueva
	if tok, _ := f.obtener(context.Background()); tok != "tok-2" || llamadas.Load() != 2 {
		t.Fatalf("debía renovar el token: %q, %d llamadas", tok, llamadas.Load())
	}
}

func TestInvalidarFuerzaUnTokenNuevo(t *testing.T) {
	var llamadas atomic.Int32
	s := servidorTokens(t, 900, &llamadas)
	reloj := time.Now()
	f := fuente(s.URL, &reloj)
	_, _ = f.obtener(context.Background())
	f.invalidar()
	if tok, _ := f.obtener(context.Background()); tok != "tok-2" {
		t.Fatalf("tras invalidar se esperaba tok-2, llegó %q", tok)
	}
}

func TestErroresDelServidorDeTokens(t *testing.T) {
	casos := []struct {
		nombre, cuerpo string
		estado         int
		contiene       string
	}{
		{"credenciales malas", `{"error":"invalid_client"}`, http.StatusUnauthorized, "respondió 401"},
		{"json roto", `{"access_token":`, http.StatusOK, "ilegible"},
		{"sin token", `{"token_type":"Bearer"}`, http.StatusOK, "sin access_token"},
		{"otro tipo", `{"access_token":"x","token_type":"mac"}`, http.StatusOK, "mac"},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(c.estado)
				_, _ = w.Write([]byte(c.cuerpo))
			}))
			defer s.Close()
			reloj := time.Now()
			if _, err := fuente(s.URL, &reloj).obtener(context.Background()); err == nil ||
				!strings.Contains(err.Error(), c.contiene) {
				t.Fatalf("se esperaba un error con %q, llegó %v", c.contiene, err)
			}
		})
	}
}

func TestServidorDeTokensCaidoOURLInvalida(t *testing.T) {
	reloj := time.Now()
	if _, err := fuente("://mal", &reloj).obtener(context.Background()); err == nil {
		t.Fatal("se esperaba error con URL inválida")
	}
	s := httptest.NewServer(http.NotFoundHandler())
	url := s.URL
	s.Close()
	if _, err := fuente(url, &reloj).obtener(context.Background()); err == nil {
		t.Fatal("se esperaba error con el servidor caído")
	}
}
