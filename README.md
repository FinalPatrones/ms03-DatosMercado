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
| Estado | Cotizaciones con caché en db04 (S3-11, HU-20) e histórico con promedio, mínimo y máximo para el gráfico del detalle. Streaming y estadísticas avanzadas (S5-09) pendientes. |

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
- SDK oficial de Alpaca en Go para el streaming de datos de mercado.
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
| `internal/proveedores/alpaca` | Adaptador de ext02: token OAuth2, snapshots y barras REST. Capa anticorrupción. |
| `internal/proveedores/falso` | Proveedor en memoria para pruebas y desarrollo local. |
| `internal/cache` | `cot:{ticker}` en Redis (db04) y una caché en memoria para local. |
| `internal/api` | Rutas Gin y formato de respuesta (montos como texto con 2 decimales). |
| `internal/app` | Configuración por variables de entorno y armado del servicio. |

## Configuración

| Variable | Por defecto | Uso |
|---|---|---|
| `PUERTO` | `8080` | Puerto HTTP. |
| `REDIS_CACHE_URL` | vacío → caché en memoria | db04. En la VPS llega en `ms03.datos.env` (inf05). |
| `PROVEEDOR_COTIZACIONES` | `alpaca` | `alpaca` o `falso` (precios de ejemplo; solo local y pruebas). |
| `ALPACA_CLIENT_ID`, `ALPACA_CLIENT_SECRET` | — | Credenciales OAuth2 *client credentials* (las de Broker API de ms05). En Infisical `/ms03` son referencias a `${prod.ms05.…}`; **nunca van en el código**. Sin credenciales ms03 arranca, pero las consultas responden 503. |
| `ALPACA_AUTH_URL` | `https://authx.alpaca.markets` | Servidor de tokens; en el sandbox, `https://authx.sandbox.alpaca.markets`. Si no trae ruta se le agrega `/v1/oauth2/token`. |
| `ALPACA_DATA_URL` | `https://data.alpaca.markets` | API de datos; en el sandbox, `https://data.sandbox.alpaca.markets`. |
| `ALPACA_API_KEY_ID`, `ALPACA_API_SECRET_KEY` | — | Alternativa: llaves de Trading API (cabeceras `APCA-*`). Solo se usan si no hay OAuth2. |
| `ALPACA_FEED` | `iex` | `iex` (plan gratuito) o `sip` (pago). |
| `COTIZACIONES_FRESCURA` | `10s` | Edad máxima para servir desde la caché sin consultar al proveedor. |
| `COTIZACIONES_TTL_RESPALDO` | `24h` | Vida de `cot:{ticker}`: respaldo cuando el proveedor falla. |
| `PROVEEDOR_TIMEOUT` | `2s` | Espera máxima a Alpaca en las cotizaciones. |
| `HISTORICO_TIMEOUT` | `5s` | Espera máxima a Alpaca en el histórico. |

## Ejecución local

Requiere Go 1.25 o superior. El punto de entrada es `cmd/servidor/main.go`.

```bash
make local                # ms03 en http://localhost:8113 con el proveedor falso y caché en memoria
curl "localhost:8113/cotizaciones?tickers=AAPL,MSFT"

make calidad              # go build, go vet, staticcheck, golangci-lint, pruebas y cobertura >= 80 %
make integracion          # colección Postman (postman/) contra ms03 con el proveedor falso
```

Con Alpaca real (sandbox), sin escribir las llaves en ningún archivo:

```bash
ALPACA_AUTH_URL=https://authx.sandbox.alpaca.markets ALPACA_DATA_URL=https://data.sandbox.alpaca.markets \
  ALPACA_CLIENT_ID=… ALPACA_CLIENT_SECRET=… PUERTO=8113 go run ./cmd/servidor
curl "localhost:8113/historico/AAPL?rango=3M"
```

Si tu Go es más nuevo que el que soportan staticcheck y golangci-lint fijados en el `Makefile`, corre con `GOTOOLCHAIN=go1.25.14 make calidad` (lo mismo que usa el CI).

## Referencias

- Catálogo de arquitectura, sección 3.2 y Figuras 1 y 2.
- [contratos.md](contratos.md)
