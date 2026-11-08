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
- [x] 04-nov · `GET /historico/{ticker}?rango=1D|1S|1M|3M|1A` con promedio, mínimo y máximo, y caché `hist:{ticker}:{rango}` (gráfico de UI-INV-03). Documentado en OpenAPI.
- [x] 04-nov · El token OAuth2 se pide al arrancar y con su propio plazo de 5 s: en frío authx tardó más de 2 s y la primera consulta respondía 503.
- [x] 04-nov · Variables de Alpaca en Infisical `/ms03` (referencias a `/ms05`) y ajuste de `inf05-Ansible/tests/integracion_infisical.yml` (en local, falta subirlo).
- [x] 08-nov · **Streaming de ticks a `ticks.{ticker}` (HU-23)**, rama `feat/ms03/streaming/ticks-redis`: WebSocket de Alpaca con el token OAuth2 en `Authorization: Bearer`, suscripción según la demanda (`PUBSUB CHANNELS ticks.*`, tope de 30), agregación cada 250 ms, reconexión con espera exponencial, proveedor falso para local y apagado ordenado con SIGTERM. Probado contra el sandbox (feed `test`, `FAKEPACA`) con Redis real. Apunte `2026-11-08-streaming-ticks.md`.
- [x] 08-nov · WebSocket del sandbox probado con el token OAuth2: funciona por cabecera Bearer; el mensaje `auth` responde 402.
- [x] 04-nov · El frontend ya consume ms03 (`FrontEnd`, rama `feat/frontend/cotizaciones-reales`): adapta el formato de `contratos.md` en `core/cotizaciones.ts`.
- [x] 08-nov · **Histórico persistente y estadísticas (S5-09 · AUD-164):** barras diarias en db03 (`mdb_mercado.barras_diarias`, Decimal128, índice único `ticker_t`) con descarga incremental; `GET /acciones/{ticker}/indicadores?ventana=` con media, varianza, desviación, volatilidad diaria y anual, SMA 20/50/200, entropía y comportamiento medio, verificadas contra pandas y numpy; `/historico` suma desviación, volatilidad y entropía del rango. Apunte `2026-11-08-historico-y-estadisticas.md`.

## Pendiente

- [ ] Correr el workflow de Ansible para que `ms03.env` de la VPS reciba las variables de Alpaca, y subir el ajuste de `inf05-Ansible/tests/integracion_infisical.yml`.
- [ ] Capitalización de mercado (CA2 de HU-20): acordado el 04-nov dejarla en `null` este sprint. Opción futura: Alpha Vantage (`OVERVIEW` → `MarketCapitalization`) con caché de 24 h.
- [ ] inf04: `location ^~ /ms03/docs/` en `nginx/acciones-ud-docs.conf` con `X-Forwarded-Prefix /ms03` y su enlace en el índice `/docs/` (§10).
- [ ] AUD-197 (S4-03c): hoy `cot:{ticker}` se escribe al consultar, no "con cada tick". Para que exista para todas las acciones habilitadas hace falta el streaming (HU-23) o un refresco periódico de la lista de ms02.
- [ ] Postman contra la VPS (`postman/vps.postman_environment.json`, con IP y token) y comprobar en el log (`consultadosAlProveedor=[]`) que la segunda llamada no fue a Alpaca.
- [ ] Caché negativa corta para tickers desconocidos (hoy cada petición con un ticker que no existe vuelve a preguntar a Alpaca).
- [ ] `GET /admin/proveedor/estado`: salud de Alpaca y consumo de cuota.
- [ ] Con el streaming en la VPS, actualizar `cot:{ticker}` con cada trade de los tickers escuchados (AUD-197): hoy el streaming solo publica en Pub/Sub.
- [ ] Verificar en la VPS, con el mercado abierto, que llegan ticks de IEX y cuántos símbolos admite de verdad la cuenta del sandbox (se asumió 30, el límite de IEX gratis).
- [ ] Alpaca admite una sola conexión de streaming por cuenta: si alguien corre ms03 en local con las mismas credenciales mientras corre la VPS, una de las dos recibe 406 y reintenta. En local usar `PROVEEDOR_COTIZACIONES=falso` o `STREAMING_HABILITADO=false`.
- [ ] Precalentar las series de las acciones habilitadas (lista de ms02) para que ms07 no espere la primera descarga.
- [ ] ms07: leer `comportamiento` (o `barras_diarias` directo, con su usuario de solo lectura) para comparar contra el comportamiento medio (S6-03).
