# Contratos — ms03 Datos de Mercado

> **Estado:** las cotizaciones (`/cotizaciones` y `/acciones/{ticker}/indicadores`) están definidas e implementadas (S3-11, HU-20), lo mismo que el histórico y el canal de tiempo real `ticks.{ticker}` (HU-23). El resto sigue en borrador.

**Convenciones de rutas**

- Las rutas públicas se exponen como `/api/<ruta>` a través de inf01 (Nginx) y requieren el JWT emitido por ms01.
- `/interno/*` solo existe en la red `backend`; nunca se publica en inf01.

## Endpoints REST

| Método | Ruta | Acceso | Descripción |
|---|---|---|---|
| GET | `/cotizaciones/{ticker}` | JWT | Última cotización desde la caché. **Implementado.** |
| GET | `/cotizaciones?tickers=A,B,C` | JWT | Cotizaciones de varias acciones (la usa el dashboard). **Implementado.** |
| GET | `/historico/{ticker}?rango=1D\|1S\|1M\|3M\|1A` | JWT | Serie histórica OHLCV con promedio, mínimo y máximo para el gráfico del detalle. **Implementado.** |
| GET | `/acciones/{ticker}/indicadores?ventana=1M\|3M\|6M\|1A` | JWT | Volumen, variación y capitalización, y estadísticas de la serie diaria (S5-09). **Implementado.** |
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

### `GET /acciones/{ticker}/indicadores?ventana=3M`

Mismas reglas y códigos que `/cotizaciones/{ticker}`, más `400 ventana_invalida`. `ventana` es opcional (`3M` por defecto): `1M` = 21 sesiones, `3M` = 63, `6M` = 126, `1A` = 252.

```json
{ "ticker": "MSFT", "volumen": 912034, "variacion": "-2.65", "variacionPct": "-0.61",
  "capitalizacion": null, "obtenidoEn": "2026-11-02T15:00:00Z", "desactualizado": false,
  "estadisticas": {
    "ventana": "3M", "sesiones": 63, "desde": "2026-08-07T04:00:00Z", "hasta": "2026-11-06T05:00:00Z",
    "media": "245.14", "varianza": "121.7153", "desviacion": "11.03",
    "volatilidadDiariaPct": "0.9152", "volatilidadAnualPct": "14.5290",
    "mediasMoviles": { "sma20": "256.76", "sma50": "248.17", "sma200": "231.02" },
    "entropia": "2.3937", "entropiaNormalizada": "0.8526", "intervalos": 7,
    "comportamiento": { "rendimientoMedioPct": "0.2513", "cambioAbsolutoMedioPct": "0.8799",
                        "rangoMedioPct": "2.1000", "volumenMedio": "2091500" },
    "desactualizado": false
  } }
```

**Estadísticas (S5-09 · HU-21 · RF-42 · CU-27).** Salen de la serie diaria guardada en db03 (`mdb_mercado.barras_diarias`). Fórmulas (iguales a pandas y numpy, verificadas en las pruebas):

| Campo | Fórmula |
|---|---|
| `media`, `varianza`, `desviacion` | Media de los cierres de la ventana; varianza **muestral** Σ(cᵢ − media)² / (n − 1) y su raíz (como `Series.var()` y `std()`). |
| `volatilidadDiariaPct` | Desviación muestral de los rendimientos logarítmicos ln(cᵢ / cᵢ₋₁), en %. |
| `volatilidadAnualPct` | La diaria × √252. |
| `mediasMoviles.smaK` | Media de los últimos K cierres guardados (aunque la ventana sea menor); `null` si hay menos de K. |
| `entropia` | Entropía de Shannon en bits de los rendimientos logarítmicos, agrupados en k = ⌈log₂ m⌉ + 1 intervalos de igual ancho (regla de Sturges, `numpy.histogram`). `intervalos` = k. |
| `entropiaNormalizada` | `entropia` / log₂ k, entre 0 (siempre el mismo movimiento) y 1 (lo más impredecible). |
| `comportamiento` | Comportamiento medio con el que ms07 compara: rendimiento simple medio, cambio absoluto medio, rango medio del día (máximo − mínimo) / cierre, todo en %, y volumen medio. |

Precios con 2 decimales; varianza, porcentajes y entropía con 4. `estadisticas` es `null` si no hay barras del ticker o si el proveedor no responde y db03 no tiene nada. Si el proveedor falla pero hay barras guardadas, salen con `desactualizado: true`.

**Descarga incremental.** La primera consulta de un ticker baja año y medio de barras diarias (para la SMA de 200). Las siguientes piden solo desde la última barra guardada, que se vuelve a pedir porque con el mercado abierto cambia. Se va al proveedor a lo sumo una vez por hora y ticker (`SERIES_FRESCURA`); el resto de las consultas solo leen db03.

### Errores

```json
{ "error": "ticker_invalido", "mensaje": "tickers inválidos (solo letras, de 1 a 5): BRK.B" }
```

### Clave en db04

`cot:{ticker}` → JSON del modelo interno con **toda la precisión** del proveedor (montos como texto decimal, p. ej. `"227.4812"`) y TTL de 24 h. La lee ms06; para saber si está fresca debe mirar `obtenidoEn`, no la existencia de la clave.

## Histórico (gráfico del detalle de la acción)

### `GET /historico/{ticker}?rango=1M`

`rango` es opcional (por defecto `1M`) y no distingue mayúsculas.

| Rango | `intervalo` | Contenido |
|---|---|---|
| `1D` | `5Min` | Última sesión con operaciones (con el mercado cerrado, la del último día hábil). |
| `1S` | `1Hour` | Últimos 7 días. |
| `1M` · `3M` · `1A` | `1Day` | Último mes, 3 meses o 12 meses. |

Las barras intradía (`1D`, `1S`) solo incluyen la sesión regular de 9:30 a 16:00 en Nueva York; se omite el pre y post mercado de IEX. Los precios vienen ajustados por *splits*.

```json
{
  "ticker": "AAPL", "rango": "3M", "intervalo": "1Day",
  "desde": "2026-08-06T04:00:00Z", "hasta": "2026-11-04T05:00:00Z",
  "barras": [
    { "t": "2026-11-04T05:00:00Z", "apertura": "341.88", "maximo": "354.47", "minimo": "341.01", "cierre": "349.56", "volumen": 2407575 }
  ],
  "estadisticas": {
    "promedio": "329.21",
    "minimo": "300.59", "minimoEn": "2026-08-12T04:00:00Z",
    "maximo": "354.47", "maximoEn": "2026-11-04T05:00:00Z",
    "variacion": "37.11", "variacionPct": "11.88",
    "desviacion": "14.02", "volatilidadPct": "1.84", "entropia": "0.81"
  },
  "fuente": "alpaca-iex", "obtenidoEn": "2026-11-05T04:04:19Z", "desactualizado": false
}
```

- `promedio`: media de los precios de **cierre** del rango.
- `minimo` / `maximo`: el precio más bajo y el más alto **negociados** en el rango (mínimos y máximos de las barras), con la hora de esa barra.
- `variacion` / `variacionPct`: del primer cierre al último.
- `desviacion`: desviación muestral de los cierres; `volatilidadPct`: desviación de los rendimientos logarítmicos entre barras (sin anualizar, porque el intervalo cambia con el rango); `entropia`: entropía normalizada de esos rendimientos (0–1). Las tres pueden ser `null` con menos de dos o tres barras.
- Montos como texto con 2 decimales; horas en RFC 3339 UTC.

| Código | Cuándo |
|---|---|
| 200 | Hay barras: frescas o, si Alpaca falla, las guardadas con `desactualizado: true`. |
| 400 | `rango_invalido` o `ticker_invalido`. |
| 404 | `sin_historico`: Alpaca respondió pero no hay barras (ticker desconocido). |
| 503 | `proveedor_no_disponible`: Alpaca no responde y no hay nada guardado. |

**Caché:** `hist:{ticker}:{rango}` en db04, con TTL de 24 h como respaldo. Se considera fresco 1 min en `1D`, 5 min en `1S` y 1 h en los demás.

## Canal de tiempo real (Redis Pub/Sub, db04) · HU-23 · **Implementado**

| Canal | Contenido | Suscriptores |
|---|---|---|
| `ticks.{ticker}` | Tick normalizado (versión 1, abajo) | ms07, ms13 |

### Cómo pedir ticks: suscribirse con `SUBSCRIBE`

ms03 **no** publica todas las acciones: cada 2 s mira qué canales `ticks.*` tienen al menos un suscriptor (`PUBSUB CHANNELS ticks.*` en db04) y se suscribe en Alpaca solo a esos tickers, más los fijos de `STREAMING_TICKERS_FIJOS`. Por eso:

- El consumidor se suscribe con **`SUBSCRIBE ticks.AAPL`** (un canal por ticker). Un `PSUBSCRIBE ticks.*` recibe los ticks, pero **no cuenta como demanda**: si nadie más pide AAPL, no llega nada.
- Al desuscribirse el último interesado, ms03 se da de baja en Alpaca en menos de 2 s.
- Tope: 30 tickers por sesión (`STREAMING_MAX_TICKERS`, límite del plan IEX gratuito). Los fijos van primero; si hay más pedidos que cupo, se descartan los últimos en orden alfabético y queda un aviso en el log.
- Ticker del canal: letras A-Z y punto, de 1 a 10 caracteres (`BRK.B`, `FAKEPACA`); canales con otro formato se ignoran.

### Mensaje (JSON, versión 1)

```json
{
  "version": 1,
  "ticker": "AAPL",
  "precio": "189.42",
  "tamano": "3",
  "bid": "189.4",
  "ask": "189.45",
  "precioEn": "2026-11-09T15:00:00.2Z",
  "en": "2026-11-09T15:00:00.2Z",
  "fuente": "alpaca-iex"
}
```

| Campo | Significado |
|---|---|
| `precio`, `tamano` | Último trade. Montos como texto decimal con toda la precisión (igual que `cot:{ticker}`). Siempre viene: no se publica un ticker sin ningún trade. |
| `bid`, `ask` | Mejor oferta; `null` hasta la primera oferta o si un lado está vacío. |
| `precioEn` | Hora del último trade (UTC). |
| `en` | Hora del último evento (trade u oferta). |
| `fuente` | `alpaca-iex`, `alpaca-sip`, `alpaca-test` (feed de prueba, símbolo `FAKEPACA`) o `falso` (local). |

- **Frecuencia:** como máximo un mensaje por ticker cada 250 ms (`STREAMING_INTERVALO_PUBLICACION`): entre dos publicaciones gana el último estado.
- **Sin garantías de entrega** (Pub/Sub): un mensaje perdido lo reemplaza el siguiente. Para el precio al conectarse, usar `GET /cotizaciones` o `cot:{ticker}`.
- Con el mercado cerrado no hay trades en IEX: el canal queda en silencio.

## Eventos publicados (RabbitMQ, con outbox)

| Evento | Canal | Consumidores |
|---|---|---|
| `FluctuacionSignificativa` | `/soporte` | ms08 |

## Datos compartidos

| Recurso | Almacén | Lectores |
|---|---|---|
| `cot:{ticker}` | db04 | ms06 (valorización del portafolio) |
| `mdb_mercado.barras_diarias` | db03 | ms07 (solo lectura), ms10 (lectura). Un documento por ticker y día: `{ ticker, t (00:00 UTC del día), apertura, maximo, minimo, cierre (Decimal128), volumen }`, índice único `ticker_t`. |

## Integraciones externas

| ID | API | Uso |
|---|---|---|
| ext02 | Alpaca Market Data | Snapshots (`GET /v2/stocks/snapshots`) para las cotizaciones y barras (`GET /v2/stocks/{t}/bars`) para el histórico, REST con feed IEX; y streaming por WebSocket (`wss://stream.data[.sandbox].alpaca.markets/v2/{feed}`) para `ticks.{ticker}` (principal). Autenticación: token OAuth2 *client credentials* con las credenciales de la Broker API (las de ms05), en el sandbox (`authx.sandbox` → `data.sandbox.alpaca.markets`). En el streaming el token va en la cabecera `Authorization: Bearer`. Alpaca admite **una sola conexión de streaming por cuenta**. |
| ext03 | Alpha Vantage | Histórico e indicadores (alterno). |
| ext04 | Polygon.io | REST y WebSocket (alterno). |
