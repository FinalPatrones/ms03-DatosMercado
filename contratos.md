# Contratos — ms03 Datos de Mercado

> **Estado:** las cotizaciones (`/cotizaciones` y `/acciones/{ticker}/indicadores`) están definidas e implementadas (S3-11, HU-20). El resto sigue en borrador.

**Convenciones de rutas**

- Las rutas públicas se exponen como `/api/<ruta>` a través de inf01 (Nginx) y requieren el JWT emitido por ms01.
- `/interno/*` solo existe en la red `backend`; nunca se publica en inf01.

## Endpoints REST

| Método | Ruta | Acceso | Descripción |
|---|---|---|---|
| GET | `/cotizaciones/{ticker}` | JWT | Última cotización desde la caché. **Implementado.** |
| GET | `/cotizaciones?tickers=A,B,C` | JWT | Cotizaciones de varias acciones (la usa el dashboard). **Implementado.** |
| GET | `/historico/{ticker}?rango=&intervalo=` | JWT | Serie histórica OHLCV para gráficos. |
| GET | `/acciones/{ticker}/indicadores` | JWT | Volumen, variación y capitalización. **Implementado.** |
| GET | `/admin/proveedor/estado` | JWT · administrador | Salud de la conexión y consumo de cuota del proveedor. |
| GET | `/docs/openapi.json` | Sin JWT | Especificación OpenAPI 3, generada desde el código. **Implementado.** |
| GET | `/docs/` | Sin JWT | Swagger UI. Detrás de inf01: `/ms03/docs/` solo por la IP, con `X-Forwarded-Prefix: /ms03`. **Implementado.** |

> `/acciones/{ticker}` (sin sufijo) pertenece a ms02. En inf01 hay que enrutar `/api/acciones/{ticker}/indicadores` hacia ms03.

## Cotizaciones (S3-11 · HU-20)

### Reglas comunes

- **Ticker:** solo letras, de 1 a 5 caracteres; se acepta en minúsculas y se responde en mayúsculas. Otro formato (`BRK.B`, `BRK1`) → 400.
- **Lote:** máximo 50 tickers distintos por petición; los repetidos se ignoran. El orden de la respuesta es el de la petición.
- **Montos:** texto con 2 decimales fijos (`"227.48"`), nunca número de punto flotante. `variacionPct` también es texto con 2 decimales (`"1.06"` = 1,06 %). `capitalizacion` es texto en dólares enteros. `volumen` es un entero.
- **Nulos:** `bid` y `ask` son `null` si el proveedor no tiene oferta (frecuente fuera de horario en IEX); `spread` es `null` si falta alguno de los dos. `cierreAnterior`, `variacion` y `variacionPct` son `null` si no hay cierre anterior.
- **Horas:** RFC 3339 en UTC. `precioEn` es la hora del último trade (con el mercado cerrado, la del cierre; no es un error). `obtenidoEn` es cuándo ms03 consultó al proveedor.
- **Caché:** un dato con menos de 10 s se sirve desde db04 sin consultar al proveedor. Los que faltan o vencieron se piden en **una sola llamada** por lote.
- **Proveedor caído o lento (más de 2 s):** se responde el último dato guardado (hasta 24 h) con `desactualizado: true` y su `obtenidoEn` original. El frontend debe mostrar el aviso de antigüedad.
- **Fuente:** con el plan gratuito de Alpaca, `fuente` es `"alpaca-iex"`: precios de una sola bolsa (IEX), no del consolidado SIP.

### Cotización

```json
{
  "ticker": "AAPL",
  "ultimoPrecio": "227.48",
  "precioEn": "2026-10-30T19:59:59.512345678Z",
  "bid": "227.45",
  "ask": "227.52",
  "spread": "0.07",
  "volumen": 1843210,
  "cierreAnterior": "225.10",
  "variacion": "2.38",
  "variacionPct": "1.06",
  "capitalizacion": null,
  "fuente": "alpaca-iex",
  "obtenidoEn": "2026-11-02T15:00:00Z",
  "desactualizado": false
}
```

`capitalizacion` es siempre `null` en este sprint: Alpaca no la entrega (pendiente acordado, ver `docs/apuntes/2026-11-02-cotizaciones-con-cache.md`).

### `GET /cotizaciones?tickers=AAPL,MSFT,ZZZZ`

| Código | Cuándo | Cuerpo |
|---|---|---|
| 200 | Hay al menos una cotización, o el proveedor respondió | `{ "cotizaciones": [Cotización…], "noEncontrados": ["ZZZZ"], "noDisponibles": [] }` |
| 400 | Sin `tickers`, formato inválido o más de 50 | Error (`tickers_requeridos`, `ticker_invalido`, `demasiados_tickers`) |
| 503 | El proveedor no responde y no hay ningún dato guardado de los pedidos | `{ "error": "proveedor_no_disponible", "mensaje": "…", "noDisponibles": ["AAPL"] }` |

- `noEncontrados`: el proveedor respondió pero no conoce el ticker. No tumba el resto del lote.
- `noDisponibles`: el proveedor falló y ese ticker nunca se había guardado. Si unos tienen dato y otros no, la respuesta es 200 con ambos.

### `GET /cotizaciones/{ticker}`

200 con una Cotización · 400 `ticker_invalido` · 404 `ticker_no_encontrado` · 503 `proveedor_no_disponible`.

### `GET /acciones/{ticker}/indicadores`

Mismas reglas y códigos que `/cotizaciones/{ticker}`.

```json
{ "ticker": "MSFT", "volumen": 912034, "variacion": "-2.65", "variacionPct": "-0.61",
  "capitalizacion": null, "obtenidoEn": "2026-11-02T15:00:00Z", "desactualizado": false }
```

### Errores

```json
{ "error": "ticker_invalido", "mensaje": "tickers inválidos (solo letras, de 1 a 5): BRK.B" }
```

### Clave en db04

`cot:{ticker}` → JSON del modelo interno con **toda la precisión** del proveedor (montos como texto decimal, p. ej. `"227.4812"`) y TTL de 24 h. La lee ms06; para saber si está fresca debe mirar `obtenidoEn`, no la existencia de la clave.

## Canal de tiempo real (Redis Pub/Sub, db04)

| Canal | Contenido | Suscriptores |
|---|---|---|
| `ticks.{ticker}` | Tick normalizado: ticker, último precio, bid, ask, spread, volumen, marca de tiempo | ms07, ms13 |

## Eventos publicados (RabbitMQ, con outbox)

| Evento | Canal | Consumidores |
|---|---|---|
| `FluctuacionSignificativa` | `/soporte` | ms08 |

## Datos compartidos

| Recurso | Almacén | Lectores |
|---|---|---|
| `cot:{ticker}` | db04 | ms06 (valorización del portafolio) |
| `mdb_mercado` | db03 | ms07 (solo lectura), ms10 (lectura) |

## Integraciones externas

| ID | API | Uso |
|---|---|---|
| ext02 | Alpaca Market Data | Snapshots REST (`GET /v2/stocks/snapshots`, feed IEX) para las cotizaciones; streaming por WebSocket y barras históricas más adelante (principal). Autenticación: token OAuth2 *client credentials* con las credenciales de la Broker API (las de ms05), en el sandbox (`authx.sandbox` → `data.sandbox.alpaca.markets`). |
| ext03 | Alpha Vantage | Histórico e indicadores (alterno). |
| ext04 | Polygon.io | REST y WebSocket (alterno). |
