# ms03 — Datos de Mercado

Microservicio de **Acciones UD**, plataforma web de day trading del proyecto final de *Diseño Arquitectural de Software y Patrones* (Universidad Distrital).

| Campo | Valor |
|---|---|
| ID | ms03 |
| Dominio | Mercado |
| Lenguaje / framework | Go · Gin |
| Almacenamiento | db03 MongoDB (`mdb_mercado`) · db04 redis-cache |
| Externos | ext02 Alpaca Market Data (principal) · ext03 Alpha Vantage y ext04 Polygon.io (alternos) |
| Contratos | [contratos.md](contratos.md) (borrador) |
| Estado | Esqueleto del framework inicializado; sin lógica de negocio |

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

- Con el plan gratuito de Alpaca, el tiempo real proviene de **IEX** (una sola bolsa), no del consolidado SIP.
- **PV-01:** cobertura de LSE, TSE y ASX.
- **PV-05:** cuotas vigentes de Alpha Vantage y Polygon.io.
- El catálogo tiene una diferencia entre las figuras y la ficha: las figuras llaman a este servicio "Monitor y Estadística de Mercado" y dan el cálculo estadístico como su responsabilidad central. Este README toma ambas descripciones; hay que unificarlas en el catálogo.

## Ejecución local

Esqueleto con Gin v1.12.0 (Go 1.25). El punto de entrada es `cmd/servidor/main.go`, con un endpoint `GET /salud`.

```bash
go test ./...             # pruebas
go run ./cmd/servidor     # levanta el servicio en http://localhost:8080 (variable PUERTO)
curl localhost:8080/salud
```

Requiere Go 1.25 o superior.

## Referencias

- Catálogo de arquitectura, sección 3.2 y Figuras 1 y 2.
- [contratos.md](contratos.md)
