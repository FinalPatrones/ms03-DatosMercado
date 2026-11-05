# 02-nov-2026 · Cotizaciones con caché en db04

Rama: `feat/ms03/cotizaciones/cotizacion-con-cache` · Tarea S3-11 (HU-20 · RF-04 · RNF-12 · CU-02 · EP-05).

## Decisiones

1. **Hexagonal.** `internal/cotizaciones` define el modelo `Cotizacion` y dos puertos: `ProveedorCotizaciones` (Alpaca hoy; Polygon o Alpha Vantage mañana) y `Cache`. El dominio no importa ni Alpaca ni Redis.
2. **Capa anticorrupción.** El adaptador `alpaca` traduce el snapshot (`latestTrade`, `latestQuote`, `dailyBar`, `prevDailyBar`) al modelo interno; ningún campo de Alpaca sale de ese paquete. Los derivados (`spread = ask − bid`, `variacion` y `variacionPct` contra el cierre anterior) los calcula el dominio, así cualquier proveedor futuro los obtiene igual.
3. **Una llamada por lote.** Se usa `GET /v2/stocks/snapshots?symbols=A,B,C&feed=iex`, y solo con los tickers que faltan o vencieron. Además, las peticiones simultáneas con el mismo lote (varios usuarios del dashboard refrescando a la vez) comparten una sola llamada (`singleflight`). Con esto el consumo de cuota no crece con el número de usuarios: a lo sumo una llamada cada 10 s por lote distinto, lejos de las ~200/min del plan gratuito.
4. **Dinero sin `float64`.** `shopspring/decimal` en todo el camino: el JSON de Alpaca se decodifica directo a decimal, la caché guarda el texto decimal con toda la precisión y la API responde texto con 2 decimales fijos (`"227.48"`). Hay una prueba de `0.1 + 0.2 = 0.3`.
5. **Caché y respaldo (CA1 y CA3).** `cot:{ticker}` se guarda con TTL de 24 h y la marca `obtenidoEn`. Si el dato tiene menos de 10 s se sirve sin llamar a Alpaca. Si Alpaca falla o pasa de 2 s, se responde el último dato con `desactualizado: true` y su hora; si nunca hubo dato, 503 con mensaje claro. Los tres tiempos se cambian por variables de entorno.
6. **Redis caído no tumba el servicio:** se registra la advertencia y se consulta al proveedor directamente.
7. **Validación:** ticker con solo letras, de 1 a 5; máximo 50 por petición. Un ticker con formato inválido devuelve 400 (es un error del cliente); un ticker con formato válido que Alpaca no conoce va a `noEncontrados` y no tumba el lote.
8. **`bid`/`ask` en cero → `null`.** Con IEX, fuera de horario la última cotización suele venir en 0. No es un error; el spread queda `null`.
9. **`/acciones/{ticker}/indicadores`** (opcional del sprint) se hizo porque sale gratis del mismo servicio. inf01 ya lo enruta a ms03.
10. **Sin validación de JWT en ms03:** la hace inf01 con `auth_request` (S3-01). Ya está enrutado: `/api/cotizaciones` y `/api/acciones/{ticker}/indicadores` → 8103 (`inf04-Despliegue/nginx/acciones-ud.conf`).
11. **`PROVEEDOR_COTIZACIONES=falso`** y caché en memoria (sin `REDIS_CACHE_URL`) para correr en local sin llaves ni Redis. En la VPS no se usa; el arranque lo advierte en el log.

## Histórico para el gráfico (04-nov)

1. **`GET /historico/{ticker}?rango=`** con 1D (barras de 5 min), 1S (1 h), 1M, 3M y 1A (diarias). Lo pide el detalle de la acción del frontend (UI-INV-03).
2. **Estadísticas en el dominio** con `decimal`: promedio de los cierres, mínimo y máximo negociados (con su hora) y variación del primer al último cierre. El frontend no recalcula nada.
3. **Solo sesión regular en intradía.** El pre y post mercado de IEX tiene muy poco volumen y distorsionaba el mínimo y el máximo; se dejan las barras que tocan 9:30–16:00 en Nueva York. En 1D se piden 5 días y se deja la última sesión, para que con el mercado cerrado el gráfico muestre el último día hábil y no quede vacío.
4. **Caché `hist:{ticker}:{rango}`** con el mismo patrón que las cotizaciones (frescura por rango, respaldo de 24 h, `desactualizado`, `singleflight`). Timeout propio de 5 s (`HISTORICO_TIMEOUT`), porque un año de barras tarda más que un snapshot.
5. **`time/tzdata` embebido**, para que la zona de Nueva York funcione en la imagen distroless.

## Restricciones conocidas

- **IEX, no SIP.** Con el plan gratuito de Alpaca los precios son de una sola bolsa (IEX, ~2–3 % del volumen). El volumen y el último precio pueden diferir de lo que muestran Google o Yahoo, que usan el consolidado. La respuesta lo indica con `fuente: "alpaca-iex"`.
- **Mercado cerrado.** Noches y fines de semana el último precio es el del cierre (`precioEn` lo muestra). Es normal.
- **Capitalización (CA2): opción (b).** Alpaca no la entrega. Queda `null` en el Sprint 3 como pendiente acordado (confirmado el 04-nov). La opción (a) sería un segundo adaptador de Alpha Vantage (`OVERVIEW` → `MarketCapitalization`) con caché de 24 h; el plan gratuito permite pocas llamadas al día.
- **Tickers con punto** (`BRK.B`) no pasan la validación pedida (solo letras). Si ms02 los autoriza, hay que ampliar la regla.

## Credenciales

- **Actualización 04-nov:** se usan las credenciales de **Broker API** de ms05 con **OAuth2 client credentials**. Infisical `/ms03` tiene `ALPACA_AUTH_URL=https://authx.sandbox.alpaca.markets`, `ALPACA_CLIENT_ID` y `ALPACA_CLIENT_SECRET` (referencias a `${prod.ms05.…}`) y `ALPACA_DATA_URL=https://data.sandbox.alpaca.markets`. Se ajustó `inf05-Ansible/tests/integracion_infisical.yml`.
- Prueba real contra el sandbox (04-nov):

  | Petición | Resultado |
  |---|---|
  | `POST authx.sandbox…/v1/oauth2/token` | 200, token `Bearer` de 15 min |
  | Snapshots con `feed=iex` y Bearer | 200 con datos reales; un ticker inexistente se omite |
  | Snapshots con `feed=sip` | 403 (el plan no incluye SIP reciente) |
  | Snapshots con HTTP Basic | 401: por eso se quitó el modo Basic |
  | Barras `1Day`, `1Hour`, `5Min` con `feed=iex` | 200 |

- El token se guarda en memoria, se renueva 60 s antes de vencer y, ante un 401, se renueva una vez y se reintenta (igual que ms05).
- Sin llaves, ms03 arranca igual (para no romper el despliegue ni `/salud`) y las cotizaciones responden 503.

## Verificación

- `go build`, `go vet`, `staticcheck` (v0.7.0) y `golangci-lint` (v2.12.0): sin hallazgos, con Go 1.25.14.
- 35 pruebas (`go test ./...`), cobertura total 93 %. Cubren: acierto de caché sin llamar al proveedor, fallo de caché con una sola llamada, solo se piden los vencidos, proveedor caído con dato viejo (`desactualizado`), proveedor caído sin dato (503), timeout de 2 s, Redis caído, 10 peticiones simultáneas → 1 llamada, spread y variación, validaciones, y el adaptador de Alpaca contra `httptest.NewServer` con un JSON de ejemplo (`testdata/snapshots.json`), incluidos 403, 429, JSON roto y timeout.
- Postman (newman) contra ms03 con el proveedor falso: 9 peticiones, 11 aserciones, 0 fallos. En el log, la segunda consulta del lote salió `desdeCache=2 consultadosAlProveedor=[]`.
- **04-nov, con Alpaca real (sandbox, en local):** `/cotizaciones?tickers=AAPL,MSFT,ZZZZ` devolvió precios reales con `fuente: "alpaca-iex"` y `ZZZZ` en `noEncontrados`; la segunda llamada salió `desdeCache=2 consultadosAlProveedor=[]`. El histórico de AAPL respondió en los 5 rangos (1D: 78 barras de 5 min; 3M: 64 diarias, promedio 329,21, mínimo 300,59, máximo 354,47).
- Fuera de horario el spread de IEX puede ser muy ancho (p. ej. MSFT 527,44 / 582,07) o faltar el ask: es normal en una sola bolsa sin sesión abierta.
- **Sin probar todavía:** la imagen Docker (Docker no estaba disponible; sí se verificó la compilación estática para Linux) y la VPS.
