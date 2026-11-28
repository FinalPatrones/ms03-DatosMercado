# ms03 — Datos de Mercado

Microservicio de **Acciones UD**, plataforma web de day trading del proyecto final de *Diseño Arquitectural de Software y Patrones* (Universidad Distrital).

| Campo | Valor |
|---|---|
| ID | ms03 |
| Dominio | Mercado |
| Lenguaje / framework | Go · Gin |
| Almacenamiento | db03 MongoDB (`mdb_mercado`) · db04 redis-cache |
| Externos | ext02 Alpaca Market Data (principal) · ext03 Alpha Vantage y ext04 Polygon.io (alternos) |
| Contratos | [contratos.md](contratos.md) |
| Estado | Cotizaciones con caché en db04 (S3-11, HU-20) e histórico con promedio, mínimo y máximo para el gráfico del detalle. Streaming de ticks a `ticks.{ticker}` según la demanda (HU-23). Estadísticas avanzadas (S5-09) pendientes. |

## Qué hace

Obtiene los precios del proveedor externo, los **normaliza a un modelo interno estable** y los distribuye: ticks en tiempo real por Redis y consultas de cotización e histórico para el dashboard. Monitorea de forma continua las bolsas y guarda las series de precios con sus propiedades estadísticas.

- Conexión por WebSocket al proveedor de datos con reconexión automática.
- Normalización: ticker, último precio, bid, ask, spread, volumen y marca de tiempo.
- Publicación de cada tick en el canal `ticks.{ticker}` de db04.
- Caché de la última cotización (`cot:{ticker}`) y de las consultas de histórico (`hist:*`).
- Descarga y almacenamiento de series históricas (barras OHLCV) en db03.
- Cálculo por activo y ventana de media, varianza, desviación estándar, entropía, volatilidad, medias móviles y comportamiento medio.
- Indicadores por acción: volumen, variación y capitalización de mercado.
- Detección de fluctuaciones significativas y publicación de `FluctuacionSignificativa`.
- Control de cuota del proveedor (limitación de llamadas REST y respuesta desde caché).

## Para qué lo hace

El day trading depende de ver precios en tiempo real. Si cada servicio hablara directamente con el proveedor, se agotaría la cuota gratuita, cada uno interpretaría un formato distinto y cambiar de proveedor obligaría a tocar todo el sistema. ms03 es la **única puerta hacia los datos de mercado**: protege la cuota, entrega a todos el mismo modelo de cotización y deja en db03 la historia y la estadística que usan las alertas (ms07) y los reportes (ms10).

## Cómo lo hace

**Stack previsto**

- Go con **Gin** para la API REST de consultas.
- WebSocket de Alpaca con `coder/websocket` (el SDK de Go no cubre OAuth2 de la Broker API en el streaming).
- `go-redis` (caché y Pub/Sub), driver oficial de MongoDB y `amqp091-go` para RabbitMQ.
- Una goroutine por conexión o por etapa de ingesta: concurrencia barata, poca memoria y binario pequeño en Docker.

**Puerto `ProveedorCotizaciones` (hexagonal):** el dominio no conoce a Alpaca. Cada proveedor (Alpaca, Alpha Vantage, Polygon) es un adaptador detrás del mismo puerto, que además actúa como **capa anticorrupción**: el resto del sistema ve siempre el mismo modelo de cotización.

**Dos canales de salida**

- Precios en tiempo real → **Redis Pub/Sub** (`ticks.{ticker}`, db04). Nunca por RabbitMQ: un tick perdido lo reemplaza el siguiente.
- Eventos de negocio (`FluctuacionSignificativa`) → **RabbitMQ** (inf02) con outbox.

**Datos**

| Almacén | Contenido |
|---|---|
| db03 · `mdb_mercado` | series OHLCV por bolsa y activo, y sus estadísticas (colecciones de series de tiempo) |
| db04 | `cot:{ticker}`, `hist:*`, canal `ticks.{ticker}` |

**Eventos**

- Publica: `ticks.{ticker}` (Redis Pub/Sub) y `FluctuacionSignificativa` (RabbitMQ, `/soporte`).

**Principios de diseño**

| Principio | Qué facilita |
|---|---|
| Inversión de dependencias (puerto/adaptador) | Cambiar de proveedor es escribir un adaptador nuevo. |
| Capa anticorrupción | El formato del proveedor no se filtra al resto del sistema. |
| Productor desacoplado (Pub/Sub) | Publica ticks sin saber quién los consume (ms07, ms13). |
| Datos efímeros por diseño | No se persiste cada tick, solo el último y los históricos. |
| Protección de recursos externos | La caché evita agotar la cuota y absorbe picos del dashboard. |

## Pendientes

- Con el plan gratuito de Alpaca, los precios provienen de **IEX** (una sola bolsa), no del consolidado SIP. Las cotizaciones lo indican con `fuente: "alpaca-iex"`.
- **Capitalización:** Alpaca no la entrega; en el Sprint 3 va `null` (ver [apunte](docs/apuntes/2026-11-02-cotizaciones-con-cache.md)).
- **PV-01:** cobertura de LSE, TSE y ASX.
- **PV-05:** cuotas vigentes de Alpha Vantage y Polygon.io.
- El catálogo tiene una diferencia entre las figuras y la ficha: las figuras llaman a este servicio "Monitor y Estadística de Mercado" y dan el cálculo estadístico como su responsabilidad central. Este README toma ambas descripciones; hay que unificarlas en el catálogo.

## Estructura

| Paquete | Qué hace |
|---|---|
| `internal/cotizaciones` | Dominio: modelo `Cotizacion`, puertos `ProveedorCotizaciones` y `Cache`, validación de tickers y el servicio con caché y respaldo. |
| `internal/historico` | Dominio del histórico: rangos (1D, 1S, 1M, 3M, 1A), filtro de sesión regular, estadísticas y servicio con caché `hist:{ticker}:{rango}`. |
| `internal/proveedores/alpaca` | Adaptador de ext02: token OAuth2 en caché, snapshots y barras REST (una llamada por lote) y `stream.go` (WebSocket). Capa anticorrupción. |
| `internal/proveedores/falso` | Proveedor en memoria para pruebas y desarrollo local; su streaming mueve los precios en centavos cada segundo. |
| `internal/ticks` | Dominio del tiempo real: modelo `Tick`, agregador (último estado por ticker), puertos `Proveedor`/`Sesion`, `Publicador` y `Demanda`, y el motor que reconecta, sigue la demanda y publica. |
| `internal/cache` | `cot:{ticker}` en Redis (db04), una caché en memoria para local, y `ticks.go`: publicación en `ticks.{ticker}` y demanda por `PUBSUB CHANNELS`. |
| `internal/api` | Rutas Gin y formato de respuesta (montos como texto con 2 decimales). `docs.go`: especificación OpenAPI 3 generada desde los DTO y Swagger UI. |
| `internal/app` | Configuración por variables de entorno y armado del servicio. |

## Configuración

| Variable | Por defecto | Uso |
|---|---|---|
| `PUERTO` | `8080` | Puerto HTTP. |
| `REDIS_CACHE_URL` | vacío → caché en memoria | db04. En la VPS llega en `ms03.datos.env` (inf05). |
| `PROVEEDOR_COTIZACIONES` | `alpaca` | `alpaca` o `falso` (precios de ejemplo; solo local y pruebas). |
| `ALPACA_CLIENT_ID`, `ALPACA_CLIENT_SECRET` | — | **Credenciales que se usan:** las de la Broker API (las mismas de ms05), por OAuth2 *client credentials*. En Infisical `/ms03` son referencias a `${prod.ms05.…}`; **nunca van en el código**. Si están, tienen prioridad sobre las llaves `ALPACA_API_*`. Sin ninguna, ms03 arranca, pero las consultas responden 503. |
| `ALPACA_AUTH_URL` | `https://authx.alpaca.markets` | Servidor de tokens OAuth2 (se le agrega `/v1/oauth2/token`). En el sandbox: `https://authx.sandbox.alpaca.markets`. Debe ser del mismo entorno que `ALPACA_DATA_URL` (si no, ms03 no arranca). El token se pide al arrancar. |
| `ALPACA_DATA_URL` | `https://data.alpaca.markets` | URL de la API de datos. En el sandbox: `https://data.sandbox.alpaca.markets`. |
| `ALPACA_API_KEY_ID`, `ALPACA_API_SECRET_KEY` | — | Alternativa: llaves de una cuenta de la Trading API, en las cabeceras `APCA-*`. Con las credenciales de la Broker API responden 401. |
| `ALPACA_AUTENTICACION_BASICA` | `false` | `true` para mandar las llaves `ALPACA_API_*` por HTTP Basic. |
| `ALPACA_FEED` | `iex` | `iex` (plan gratuito) o `sip` (pago). |
| `COTIZACIONES_FRESCURA` | `10s` | Edad máxima para servir desde la caché sin consultar al proveedor. |
| `COTIZACIONES_TTL_RESPALDO` | `24h` | Vida de `cot:{ticker}`: respaldo cuando el proveedor falla. |
| `PROVEEDOR_TIMEOUT` | `2s` | Espera máxima a Alpaca en las cotizaciones. |
| `HISTORICO_TIMEOUT` | `5s` | Espera máxima a Alpaca en el histórico. |
| `STREAMING_HABILITADO` | `true` | Streaming de ticks. Además necesita `REDIS_CACHE_URL` y credenciales (o el proveedor `falso`); si falta algo, queda apagado y `/salud` muestra `"streaming": null`. |
| `ALPACA_STREAM_URL` | del entorno de `ALPACA_DATA_URL` | `wss://stream.data.sandbox.alpaca.markets` en el sandbox. |
| `ALPACA_STREAM_FEED` | `ALPACA_FEED` | `test` da datos de prueba a toda hora (símbolo `FAKEPACA`), útil con el mercado cerrado. |
| `STREAMING_TICKERS_FIJOS` | vacío | Tickers que se escuchan siempre, separados por comas. |
| `STREAMING_MAX_TICKERS` | `30` | Tope de símbolos por sesión (IEX gratuito: 30). |
| `STREAMING_INTERVALO_PUBLICACION` | `250ms` | Cada cuánto se publican los ticks acumulados. |
| `STREAMING_INTERVALO_DEMANDA` | `2s` | Cada cuánto se revisan los canales con suscriptores. |
| `MONGO_URL` | vacío → series en memoria | db03 (`mdb_mercado`). En la VPS llega en `ms03.datos.env` (inf05). |
| `SERIES_FRESCURA` | `1h` | Cada cuánto se piden a Alpaca las barras diarias nuevas de un ticker. |

## Ejecución local

Requiere Go 1.25 o superior. El punto de entrada es `cmd/servidor/main.go`.

```bash
make local                # ms03 en http://localhost:8113 con el proveedor falso y caché en memoria
curl "localhost:8113/cotizaciones?tickers=AAPL,MSFT"

make calidad              # go build, go vet, staticcheck, golangci-lint, pruebas y cobertura >= 80 %
make integracion          # colección Postman (postman/) contra ms03 con el proveedor falso
```

Con Alpaca real (sandbox), tomando las credenciales de Infisical sin escribirlas:

```bash
infisical run --env prod --path /ms03 -- go run ./cmd/servidor
curl "localhost:8113/historico/AAPL?rango=3M"
```

O pasándolas como variables de entorno en la misma línea (`ALPACA_AUTH_URL=… ALPACA_DATA_URL=… ALPACA_CLIENT_ID=… ALPACA_CLIENT_SECRET=… go run ./cmd/servidor`); nunca en un archivo versionado.

Ticks en local (con un Redis): `docker run -d -p 6379:6379 redis:7-alpine`, luego `PROVEEDOR_COTIZACIONES=falso REDIS_CACHE_URL=redis://localhost:6379/0 go run ./cmd/servidor` y en otra terminal `redis-cli SUBSCRIBE ticks.AAPL`. Con Alpaca y el mercado cerrado: `ALPACA_STREAM_FEED=test` y `SUBSCRIBE ticks.FAKEPACA`.

Documentación de la API: `http://localhost:8113/docs/` (Swagger UI) y `/docs/openapi.json`. Detrás de inf01 se publica como `/ms03/docs/`, solo por la IP.

Sin Go instalado, cualquier meta corre en Docker: `docker run --rm -v "$PWD":/src -w /src golang:1.25 make calidad`.

Si tu Go es más nuevo que el que soportan staticcheck y golangci-lint fijados en el `Makefile`, corre con `GOTOOLCHAIN=go1.25.14 make calidad` (lo mismo que usa el CI).

## Referencias

- Catálogo de arquitectura, sección 3.2 y Figuras 1 y 2.
- [contratos.md](contratos.md)

## Licencia

Software propietario. © 2026 Daniel Mateo Ballesteros Molina, Carlos Alberto Barriga Gamez, Laura Culma y Alejandro Nuñez. Todos los derechos reservados.

No se permite usar, copiar, modificar, distribuir ni desplegar este código sin autorización escrita de los titulares. El docente y los evaluadores de la Universidad Distrital pueden consultarlo y ejecutarlo para revisarlo y calificarlo. Las dependencias de terceros conservan sus propias licencias. Las condiciones completas están en [`LICENSE`](LICENSE).
