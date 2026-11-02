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

## Restricciones conocidas

- **IEX, no SIP.** Con el plan gratuito de Alpaca los precios son de una sola bolsa (IEX, ~2–3 % del volumen). El volumen y el último precio pueden diferir de lo que muestran Google o Yahoo, que usan el consolidado. La respuesta lo indica con `fuente: "alpaca-iex"`.
- **Mercado cerrado.** Noches y fines de semana el último precio es el del cierre (`precioEn` lo muestra). Es normal.
- **Capitalización (CA2): opción (b).** Alpaca no la entrega. Queda `null` en el Sprint 3 como pendiente acordado. La opción (a) sería un segundo adaptador de Alpha Vantage (`OVERVIEW` → `MarketCapitalization`) con caché de 24 h; el plan gratuito permite pocas llamadas al día, así que solo sirve si la lista de acciones del dashboard es corta. **Falta confirmarlo con el equipo.**
- **Tickers con punto** (`BRK.B`) no pasan la validación pedida (solo letras). Si ms02 los autoriza, hay que ampliar la regla.

## Credenciales

- Infisical `/ms03` hoy solo tiene `SECRET_APP` (`inf05-Ansible/tests/integracion_infisical.yml`). Hay que agregar `ALPACA_API_KEY_ID` y `ALPACA_API_SECRET_KEY` (preguntar a Mateo) y correr el workflow de Ansible.
- Las llaves de `/ms05` (`ALPACA_CLIENT_ID`/`SECRET`) son de **Broker API**. Si se decide reutilizarlas, ms03 lo soporta con `ALPACA_AUTENTICACION_BASICA=true` (HTTP Basic) y, si son de sandbox, `ALPACA_DATA_URL=https://data.sandbox.alpaca.markets`. Falta verificarlo contra Alpaca.
- Sin llaves, ms03 arranca igual (para no romper el despliegue ni `/salud`) y las cotizaciones responden 503.

## Verificación

- `go build`, `go vet`, `staticcheck` (v0.7.0) y `golangci-lint` (v2.12.0): sin hallazgos, con Go 1.25.14.
- 35 pruebas (`go test ./...`), cobertura total 93 %. Cubren: acierto de caché sin llamar al proveedor, fallo de caché con una sola llamada, solo se piden los vencidos, proveedor caído con dato viejo (`desactualizado`), proveedor caído sin dato (503), timeout de 2 s, Redis caído, 10 peticiones simultáneas → 1 llamada, spread y variación, validaciones, y el adaptador de Alpaca contra `httptest.NewServer` con un JSON de ejemplo (`testdata/snapshots.json`), incluidos 403, 429, JSON roto y timeout.
- Postman (newman) contra ms03 con el proveedor falso: 9 peticiones, 11 aserciones, 0 fallos. En el log, la segunda consulta del lote salió `desdeCache=2 consultadosAlProveedor=[]`.
- **Sin probar todavía:** Alpaca real (faltan llaves), la imagen Docker (Docker no estaba disponible; sí se verificó la compilación estática para Linux del Dockerfile) y la VPS.
