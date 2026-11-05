# 02-nov-2026 · OAuth2 con Alpaca, documentación OpenAPI y prueba de punta a punta

Rama: `feat/ms03/datos-mercado/cotizacion-cache`, sobre lo que ya está en `main` (S3-11, commit `53015ee`). Tareas: S3-11 (AUD-139), S4-03c (AUD-197). Contexto: `ProyectoFinal/docs/apuntes/2026-11-02-ms03-credenciales-alpaca-market-data.md`.

## Problema

ms03 se autenticaba con las cabeceras `APCA-*` o con HTTP Basic. Con las credenciales disponibles (la Broker API de `/ms05`), contra `data.sandbox.alpaca.markets` **las dos respondieron 401** (probado hoy). Lo único que funciona es OAuth2 *client credentials*: el token se pide en `authx.sandbox.alpaca.markets/v1/oauth2/token` y se usa como `Bearer`. Sin este cambio, en la VPS las cotizaciones responderían siempre 503.

## Decisiones

1. **OAuth2 en el adaptador** (`internal/proveedores/alpaca/token.go`). Si están `ALPACA_CLIENT_ID` y `ALPACA_CLIENT_SECRET`, tienen prioridad sobre las llaves `ALPACA_API_*`, que se conservan para una cuenta de la Trading API.
   - El token (15 min) se guarda en memoria y se renueva **60 s antes** de vencer. Un candado evita pedir varios a la vez.
   - Ante un 401 de datos se descarta el token y se reintenta **una sola vez**. Si sigue en 401, el error sube y aplica el respaldo de la caché.
   - Si falla el token, no se consultan datos.
2. **Mismo entorno o no arranca.** Si `ALPACA_DATA_URL` y `ALPACA_AUTH_URL` no son ambas de sandbox o ambas de producción, la configuración es inválida: un token del sandbox da 401 en producción. Es mejor fallar al arrancar que descubrirlo con 503 en el dashboard.
3. **Nombres de variables iguales a los de `/ms05`** (`ALPACA_CLIENT_ID`, `ALPACA_CLIENT_SECRET`). Así `/ms03` puede referenciarlas desde `/ms05` en Infisical en lugar de copiarlas.
4. **OpenAPI 3 generada desde el código** (§10), con `swaggest/openapi-go`. Se eligió en vez de `huma` o `swaggo`: `huma` obligaba a reescribir los handlers de Gin y `swaggo` v1 genera Swagger 2.0.
   - La especificación sale de los mismos DTO que responde la API (`CotizacionJSON`, `LoteJSON`, `ErrorJSON`, `NoDisponibleJSON`), con ejemplos ficticios en sus etiquetas.
   - `docs.go` tiene la tabla de operaciones. `TestEspecificacionCubreLasRutas` falla si se registra una ruta sin documentarla.
   - Incluye servidores `/api` y `/`, y el esquema `bearer` JWT en las tres operaciones.
5. **Swagger UI embebido** (`swaggest/swgui/v5emb`, sin CDN). Arma sus enlaces con `X-Forwarded-Prefix`, que se valida contra una ruta simple: sirve en `/docs/` y en `/ms03/docs/`.
6. El 503 del lote pasó de `gin.H` a un tipo (`NoDisponibleJSON`) para poder documentarlo. El JSON es el mismo.

## Verificación

- `make calidad` (en `golang:1.25`, Go 1.25.14): `go build`, `go vet`, staticcheck 0.7.0 y golangci-lint 2.12.0 sin hallazgos. Pruebas en verde; cobertura total **93,5 %** (antes 91,8 %).
- Pruebas nuevas:
  - token: reutilización, renovación a 1 min de vencer, invalidación, errores del servidor de tokens;
  - OAuth2: 1 token para 3 consultas, reintento ante 401 una sola vez, sin token no se consultan datos;
  - configuración: OAuth2 y entornos mezclados;
  - documentación: OpenAPI 3, servidores, bearer, cobertura de rutas, prefijo y recursos de Swagger UI.
- **Integración real con la imagen Docker** del `Dockerfile` (33 MB). ms03 corrió con un Redis 7 como db04 (contraseña, `allkeys-lru`, sin volumen) y Alpaca sandbox, con las credenciales de `/ms05` inyectadas por Infisical:
  - arranque: `autenticacion=oauth2`;
  - Postman (newman): **10 peticiones, 12 aserciones, 0 fallos**, incluida la nueva de `/docs/openapi.json`;
  - caché: la segunda consulta del lote salió `desdeCache=2 consultadosAlProveedor=[]`; `cot:AAPL` y `cot:MSFT` quedaron en db04 con TTL de 24 h;
  - HU-20 CA3: con credenciales inválidas sobre el mismo Redis, AAPL respondió 200 `desactualizado: true` con su `obtenidoEn` original y NVDA (nunca guardado) 503 `proveedor_no_disponible`;
  - Swagger UI con `X-Forwarded-Prefix: /ms03` enlazó `/ms03/docs/openapi.json` y sus recursos.

## Hallazgos

- **Datos del sandbox de prueba:** MSFT con bid 487,07 y ask 539,88 (spread 52,81) con último trade en 507,59. El precio se toma de `latestTrade`, como ya hacía el adaptador; el spread se muestra tal como llega.
- **Formato distinto en el frontend:** su modelo `Cotizacion` (`FrontEnd/src/app/core/modelos.ts`) espera `precio`, `actualizado` y `desactualizada`, con números y con `empresa`. ms03 responde `ultimoPrecio`, `precioEn` y `desactualizado`, con montos como texto, según `contratos.md`. El nombre de la empresa es del catálogo de ms02. Lo adapta el frontend cuando deje de simular precios (anotado en el backlog global).
- ZZZZ se volvió a pedir a Alpaca en cada consulta: confirma el pendiente de la caché negativa.
