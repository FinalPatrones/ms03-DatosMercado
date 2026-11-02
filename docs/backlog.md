# Backlog — ms03 Datos de Mercado

Tareas propias de este repositorio. Las globales y de interoperabilidad están en `ProyectoFinal/backlog.md`.

Estados: `[ ]` pendiente · `[~]` en curso · `[x]` hecho (con fecha).

## Hecho

- [x] 02-nov · `GET /cotizaciones/{ticker}`, `GET /cotizaciones?tickers=` y `GET /acciones/{ticker}/indicadores` con caché `cot:{ticker}` en db04 (10 s de frescura, 24 h de respaldo) — S3-11 (HU-20 · RF-04 · RNF-12).
- [x] 02-nov · Puerto `ProveedorCotizaciones` con adaptadores `alpaca` (snapshots REST, feed IEX) y `falso`.
- [x] 02-nov · Respaldo cuando Alpaca falla o tarda más de 2 s: último dato con `desactualizado: true`; sin dato → 503.
- [x] 02-nov · `Makefile` (`make calidad`, `make integracion`, `make local`), `.golangci.yml` y `.github/workflows/calidad.yml` en los PR hacia `main`.
- [x] 02-nov · Colección Postman (`postman/`) con entornos local y VPS.

## Pendiente

- [ ] **Llaves de Alpaca Market Data en Infisical `/ms03`** (`ALPACA_API_KEY_ID`, `ALPACA_API_SECRET_KEY`) y correr el workflow de Ansible. Hoy `/ms03` solo tiene `SECRET_APP`, así que en la VPS las cotizaciones responden 503. Preguntar a Mateo. Si se reutilizan las llaves de Broker API de `/ms05`, agregar `ALPACA_AUTENTICACION_BASICA=true` (y `ALPACA_DATA_URL=https://data.sandbox.alpaca.markets` si son de sandbox).
- [ ] Ajustar `inf05-Ansible/tests/integracion_infisical.yml` (hoy espera `prueba_claves.ms03 == ['SECRET_APP']`) cuando se agreguen las llaves.
- [ ] Capitalización de mercado (CA2 de HU-20): decidir con el equipo si se pide a Alpha Vantage (`OVERVIEW` → `MarketCapitalization`, caché de 24 h por la cuota diaria) o se deja para otro sprint. Hoy va `null`.
- [ ] Acordar con el frontend (S3-12) el formato de montos: texto con 2 decimales fijos.
- [ ] Postman contra la VPS (`postman/vps.postman_environment.json`, con IP y token) y comprobar en el log (`consultadosAlProveedor=[]`) que la segunda llamada no fue a Alpaca.
- [ ] Caché negativa corta para tickers desconocidos (hoy cada petición con un ticker que no existe vuelve a preguntar a Alpaca).
- [ ] `GET /admin/proveedor/estado`: salud de Alpaca y consumo de cuota.
- [ ] Streaming por WebSocket y publicación en `ticks.{ticker}` (HU-23).
- [ ] Histórico y estadísticas en db03 (S5-09).
