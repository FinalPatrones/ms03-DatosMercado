# Backlog — ms03 Datos de Mercado

Tareas propias de este repositorio. Las globales y de interoperabilidad están en `ProyectoFinal/backlog.md`.

Estados: `[ ]` pendiente · `[~]` en curso · `[x]` hecho (con fecha).

## Hecho

- [x] 02-nov · `GET /cotizaciones/{ticker}`, `GET /cotizaciones?tickers=` y `GET /acciones/{ticker}/indicadores` con caché `cot:{ticker}` en db04 (10 s de frescura, 24 h de respaldo) — S3-11 (HU-20 · RF-04 · RNF-12).
- [x] 02-nov · Puerto `ProveedorCotizaciones` con adaptadores `alpaca` (snapshots REST, feed IEX) y `falso`.
- [x] 02-nov · Respaldo cuando Alpaca falla o tarda más de 2 s: último dato con `desactualizado: true`; sin dato → 503.
- [x] 02-nov · `Makefile` (`make calidad`, `make integracion`, `make local`), `.golangci.yml` y `.github/workflows/calidad.yml` en los PR hacia `main`.
- [x] 02-nov · Colección Postman (`postman/`) con entornos local y VPS.
- [x] 04-nov · Autenticación OAuth2 *client credentials* con Alpaca (credenciales de Broker API de ms05), probada contra el sandbox real.
- [x] 04-nov · `GET /historico/{ticker}?rango=1D|1S|1M|3M|1A` con promedio, mínimo y máximo, y caché `hist:{ticker}:{rango}` (gráfico de UI-INV-03).
- [x] 04-nov · Variables de Alpaca en Infisical `/ms03` (referencias a `/ms05`).

## Pendiente

- [ ] Correr el workflow de Ansible para que `ms03.env` de la VPS reciba las variables de Alpaca, y subir el ajuste de `inf05-Ansible/tests/integracion_infisical.yml` (hecho en local, sin commit).
- [ ] Capitalización de mercado (CA2 de HU-20): acordado el 04-nov dejarla en `null` este sprint. Opción futura: Alpha Vantage (`OVERVIEW` → `MarketCapitalization`) con caché de 24 h.
- [ ] Acordar con el frontend (S3-12) el formato de montos: texto con 2 decimales fijos.
- [ ] Postman contra la VPS (`postman/vps.postman_environment.json`, con IP y token) y comprobar en el log (`consultadosAlProveedor=[]`) que la segunda llamada no fue a Alpaca.
- [ ] Caché negativa corta para tickers desconocidos (hoy cada petición con un ticker que no existe vuelve a preguntar a Alpaca).
- [ ] `GET /admin/proveedor/estado`: salud de Alpaca y consumo de cuota.
- [ ] Streaming por WebSocket y publicación en `ticks.{ticker}` (HU-23).
- [ ] Histórico persistente y estadísticas avanzadas en db03 (varianza, volatilidad, medias móviles; S5-09).
