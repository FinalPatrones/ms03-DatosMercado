package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func routerConDocs(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	Registrar(r, nil)
	RegistrarHistorico(r, nil)
	if err := RegistrarDocs(r); err != nil {
		t.Fatal(err)
	}
	return r
}

func pedir(r http.Handler, ruta string, cabeceras map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, ruta, nil)
	for k, v := range cabeceras {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

type especificacion struct {
	OpenAPI string                                `json:"openapi"`
	Servers []struct{ URL string }                `json:"servers"`
	Paths   map[string]map[string]json.RawMessage `json:"paths"`
	Comps   struct {
		Security map[string]struct{ Scheme string } `json:"securitySchemes"`
	} `json:"components"`
}

func TestEspecificacionOpenAPI3(t *testing.T) {
	w := pedir(routerConDocs(t), "/docs/openapi.json", nil)
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("%d %s", w.Code, w.Header().Get("Content-Type"))
	}
	var e especificacion
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(e.OpenAPI, "3.") {
		t.Fatalf("se esperaba OpenAPI 3, llegó %q", e.OpenAPI)
	}
	if len(e.Servers) != 2 || e.Servers[0].URL != "/api" || e.Servers[1].URL != "/" {
		t.Fatalf("servidores: %+v", e.Servers)
	}
	if e.Comps.Security[esquemaJWT].Scheme != "bearer" {
		t.Fatalf("falta el esquema bearer: %+v", e.Comps.Security)
	}
	cuerpo := w.Body.String()
	for _, debe := range []string{`"ultimoPrecio"`, `"noEncontrados"`, `"227.48"`, `"503"`, `"404"`, `"jwt":[]`, `"/historico/{ticker}"`, `"promedio"`} {
		if !strings.Contains(cuerpo, debe) {
			t.Errorf("la especificación no contiene %s", debe)
		}
	}
}

// Toda ruta de Registrar debe estar documentada, y nada más.
func TestEspecificacionCubreLasRutas(t *testing.T) {
	r := routerConDocs(t)
	var e especificacion
	if err := json.Unmarshal(pedir(r, "/docs/openapi.json", nil).Body.Bytes(), &e); err != nil {
		t.Fatal(err)
	}
	parametro := regexp.MustCompile(`:([a-z]+)`)
	rutas := 0
	for _, ruta := range r.Routes() {
		if strings.HasPrefix(ruta.Path, "/docs") {
			continue
		}
		rutas++
		openapi := parametro.ReplaceAllString(ruta.Path, "{$1}")
		if _, ok := e.Paths[openapi][strings.ToLower(ruta.Method)]; !ok {
			t.Errorf("%s %s no está en la especificación", ruta.Method, openapi)
		}
	}
	if rutas != len(operaciones) {
		t.Errorf("%d rutas registradas y %d documentadas", rutas, len(operaciones))
	}
}

func TestSwaggerUIRespetaXForwardedPrefix(t *testing.T) {
	r := routerConDocs(t)

	directo := pedir(r, "/docs/", nil)
	if directo.Code != http.StatusOK || !strings.Contains(directo.Body.String(), `"/docs/openapi.json"`) {
		t.Fatalf("directo: %d", directo.Code)
	}
	tras := pedir(r, "/docs/", map[string]string{"X-Forwarded-Prefix": "/ms03"})
	if !strings.Contains(tras.Body.String(), `"/ms03/docs/openapi.json"`) ||
		!strings.Contains(tras.Body.String(), `/ms03/docs/swagger-ui-bundle.js`) {
		t.Fatal("detrás de inf01 los enlaces deben llevar /ms03")
	}
	malo := pedir(r, "/docs/", map[string]string{"X-Forwarded-Prefix": `/x"><script>`})
	if strings.Contains(malo.Body.String(), "<script>\"") || !strings.Contains(malo.Body.String(), `"/docs/openapi.json"`) {
		t.Fatal("un prefijo inválido debe ignorarse")
	}

	if js := pedir(r, "/docs/swagger-ui-bundle.js", nil); js.Code != http.StatusOK || js.Body.Len() < 1000 {
		t.Fatalf("recursos embebidos: %d (%d bytes)", js.Code, js.Body.Len())
	}
	if red := pedir(r, "/docs", nil); red.Code != http.StatusMovedPermanently || red.Header().Get("Location") != "/docs/" {
		t.Fatalf("redirección: %d %q", red.Code, red.Header().Get("Location"))
	}
}

func TestSwaggerUILimitaLosPrefijosGuardados(t *testing.T) {
	ui := &swaggerUI{porPrefijo: map[string]http.Handler{}}
	for _, p := range []string{"/a", "/b", "/c", "/d", "/e", "/f", "/g", "/h", "/i", "/j"} {
		if ui.para(p) == nil {
			t.Fatal("handler nulo")
		}
	}
	if len(ui.porPrefijo) != maxPrefijos {
		t.Fatalf("se guardaron %d prefijos", len(ui.porPrefijo))
	}
}
