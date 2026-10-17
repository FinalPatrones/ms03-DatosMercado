# Contratos — ms03 Datos de Mercado

> **Estado: borrador.** Solo se enuncian los endpoints y eventos que debe tener el servicio. Los esquemas de petición y respuesta, los códigos de error y el versionado se definirán durante el desarrollo.

**Convenciones de rutas**

- Las rutas públicas se exponen como `/api/<ruta>` a través de inf01 (Nginx) y requieren el JWT emitido por ms01.
- `/interno/*` solo existe en la red `backend`; nunca se publica en inf01.

## Endpoints REST

| Método | Ruta | Acceso | Descripción |
|---|---|---|---|
| GET | `/cotizaciones/{ticker}` | JWT | Última cotización desde la caché. |
| GET | `/cotizaciones?tickers=A,B,C` | JWT | Cotizaciones de varias acciones. |
| GET | `/historico/{ticker}?rango=&intervalo=` | JWT | Serie histórica OHLCV para gráficos. |
| GET | `/acciones/{ticker}/indicadores` | JWT | Volumen, variación y capitalización. |
| GET | `/admin/proveedor/estado` | JWT · administrador | Salud de la conexión y consumo de cuota del proveedor. |

> `/acciones/{ticker}` (sin sufijo) pertenece a ms02. En inf01 hay que enrutar `/api/acciones/{ticker}/indicadores` hacia ms03.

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
| ext02 | Alpaca Market Data | Streaming por WebSocket y barras históricas (principal). |
| ext03 | Alpha Vantage | Histórico e indicadores (alterno). |
| ext04 | Polygon.io | REST y WebSocket (alterno). |
