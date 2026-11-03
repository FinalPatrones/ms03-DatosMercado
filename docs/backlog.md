# Backlog — ms03 Datos de Mercado

Tareas propias de este repositorio. Las globales y de interoperabilidad están en `ProyectoFinal/backlog.md`.

Estados: `[ ]` pendiente · `[~]` en curso · `[x]` hecho (con fecha).

## Hecho

- [x] 02-nov · `GET /cotizaciones/{ticker}`, `GET /cotizaciones?tickers=` y `GET /acciones/{ticker}/indicadores` con caché `cot:{ticker}` en db04 (10 s de frescura, 24 h de respaldo) — S3-11 (HU-20 · RF-04 · RNF-12).
- [x] 02-nov · Puerto `ProveedorCotizaciones` con adaptadores `alpaca` (snapshots REST, feed IEX) y `falso`.
- [x] 02-nov · Respaldo cuando Alpaca falla o tarda más de 2 s: último dato con `desactualizado: true`; sin dato → 503.
- [x] 02-nov · `Makefile` (`make calidad`, `make integracion`, `make local`), `.golangci.yml` y `.github/workflows/calidad.yml` en los PR hacia `main`.
- [x] 02-nov · Colección Postman (`postman/`) con entornos local y VPS.
- [x] 02-nov · **OAuth2 client credentials con Alpaca** (credenciales de la Broker API, las de ms05), con token en caché y reintento ante 401. Basic y `APCA-*` respondían 401 con esas credenciales. Apunte `2026-11-02-oauth2-alpaca-y-openapi.md`.
- [x] 02-nov · Documentación OpenAPI 3 generada desde los DTO (`/docs/openapi.json`) y Swagger UI embebido en `/docs/` con `X-Forwarded-Prefix` (§10). Petición en Postman.
- [x] 02-nov · Probado de punta a punta con la imagen Docker, Redis real y Alpaca sandbox: Postman 10/10, caché y respaldo (HU-20 CA3) verificados.
- [x] 02-nov · `docs/pr/` en el `.gitignore`.

## Pendiente

- [ ] **Credenciales en Infisical `/ms03`** y correr el workflow de Ansible: `ALPACA_CLIENT_ID` y `ALPACA_CLIENT_SECRET` (referenciadas desde `/ms05`), `ALPACA_AUTH_URL=https://authx.sandbox.alpaca.markets` y `ALPACA_DATA_URL=https://data.sandbox.alpaca.markets`. La carpeta `/ms03` todavía no existe, así que en la VPS las cotizaciones responderán 503 hasta crearla. El asistente no puede escribir en Infisical.
- [ ] Ajustar `inf05-Ansible/tests/integracion_infisical.yml` (hoy espera `prueba_claves.ms03 == ['SECRET_APP']`) cuando se agreguen las llaves.
- [ ] Capitalización de mercado (CA2 de HU-20): decidir con el equipo si se pide a Alpha Vantage (`OVERVIEW` → `MarketCapitalization`, caché de 24 h por la cuota diaria) o se deja para otro sprint. Hoy va `null`.
- [ ] Acordar con el frontend (S3-12) el formato: su modelo usa `precio`, `actualizado`, `desactualizada`, números y `empresa`; ms03 responde según `contratos.md` (`ultimoPrecio`, `precioEn`, `desactualizado`, texto con 2 decimales, sin empresa, que es de ms02).
- [ ] inf04: `location ^~ /ms03/docs/` en `nginx/acciones-ud-docs.conf` con `X-Forwarded-Prefix /ms03` y su enlace en el índice `/docs/` (§10).
- [ ] AUD-197 (S4-03c): hoy `cot:{ticker}` se escribe al consultar, no "con cada tick". Para que exista para todas las acciones habilitadas hace falta el streaming (HU-23) o un refresco periódico de la lista de ms02.
- [ ] Probar el WebSocket del sandbox (`stream.data.sandbox.alpaca.markets`) con el token OAuth2 antes de HU-23.
- [ ] Postman contra la VPS (`postman/vps.postman_environment.json`, con IP y token) y comprobar en el log (`consultadosAlProveedor=[]`) que la segunda llamada no fue a Alpaca.
- [ ] Caché negativa corta para tickers desconocidos (hoy cada petición con un ticker que no existe vuelve a preguntar a Alpaca).
- [ ] `GET /admin/proveedor/estado`: salud de Alpaca y consumo de cuota.
- [ ] Streaming por WebSocket y publicación en `ticks.{ticker}` (HU-23).
- [ ] Histórico y estadísticas en db03 (S5-09).
