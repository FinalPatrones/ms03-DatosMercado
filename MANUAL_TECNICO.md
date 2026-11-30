# Manual técnico — ms03: Datos de Mercado

## 1. Descripción general

**ms03** es el componente de **Acciones UD** que obtiene, normaliza y distribuye datos dinámicos de mercado. Expone cotizaciones, históricos OHLCV e indicadores estadísticos y publica precios en tiempo real para los consumidores internos.

Sus responsabilidades son:

- Consultar snapshots de cotización y traducirlos a un modelo independiente del proveedor.
- Servir cotizaciones por activo o lote con caché y respaldo ante fallos externos.
- Obtener barras históricas y calcular estadísticas del rango solicitado.
- Sincronizar y persistir barras diarias para estadísticas por ventanas de sesiones.
- Mantener una conexión de streaming con Alpaca y publicar ticks agregados según la demanda de Redis.
- Exponer salud operativa y documentación OpenAPI.

Los adaptadores disponibles son Alpaca y un proveedor falso para desarrollo y pruebas. El catálogo estático y los calendarios se administran en ms02; ms03 trabaja con precios, barras e indicadores. Las series diarias se descargan bajo demanda al consultar indicadores y los ticks se transmiten de forma efímera.

## 2. Tecnologías y arquitectura interna

### 2.1. Stack

| Tecnología | Versión declarada / función |
|---|---|
| Go | `1.25.14` en el módulo |
| Gin | `1.12.0`; API HTTP y recuperación de pánicos |
| coder/websocket | `1.8.14`; conexión de streaming |
| go-redis/v9 | `9.22.0`; caché y Pub/Sub |
| MongoDB Go Driver v2 | `2.5.0`; persistencia de barras diarias |
| shopspring/decimal | `1.6.0`; representación decimal de precios |
| x/sync | `0.22.0`; agrupación de consultas simultáneas con singleflight |
| openapi-go y swgui | Especificación OpenAPI a partir de DTO y Swagger UI |
| slog, net/http, context | Logs, servidor, plazos y cancelación |
| Docker multietapa y distroless | Binario estático y ejecución sin usuario privilegiado |

Las dependencias y sus sumas se mantienen en [go.mod](go.mod) y [go.sum](go.sum).

### 2.2. Estructura y patrones

| Ruta | Responsabilidad |
|---|---|
| [cmd/servidor/main.go](cmd/servidor/main.go) | Arranque HTTP, señales y apagado |
| [internal/app](internal/app) | Variables de entorno, composición de dependencias y ciclo de vida |
| [internal/api](internal/api) | Endpoints, DTO, errores, OpenAPI y Swagger UI |
| [internal/cotizaciones](internal/cotizaciones) | Cotización, puertos, reglas de tickers y servicio de consultas |
| [internal/historico](internal/historico) | Rangos, barras OHLCV, filtros y estadísticas del gráfico |
| [internal/series](internal/series) | Sincronización incremental y almacenes MongoDB/memoria |
| [internal/estadisticas](internal/estadisticas) | Cálculos puros sobre series de precios |
| [internal/ticks](internal/ticks) | Agregación, demanda, sesión y reconexión del streaming |
| [internal/cache](internal/cache) | Adaptadores Redis y memoria, publicación y detección de demanda |
| [internal/proveedores/alpaca](internal/proveedores/alpaca) | OAuth2, snapshots, barras y WebSocket del proveedor |
| [internal/proveedores/falso](internal/proveedores/falso) | Datos de ejemplo y streaming simulado |
| [postman](postman), [contratos.md](contratos.md) | Colección HTTP y contratos escritos |
| [Makefile](Makefile), [.golangci.yml](.golangci.yml), [.github/workflows](.github/workflows) | Calidad y automatización |

Se aplica arquitectura de **puertos y adaptadores**: los servicios dependen de interfaces de proveedor, caché, almacén y publicación. El adaptador Alpaca actúa como **capa anticorrupción**, evitando que su formato externo se propague al dominio. La composición se realiza en el paquete de aplicación.

La caché usa lectura previa y consulta externa ante ausencia o vencimiento de frescura. `singleflight` comparte llamadas concurrentes por lote de cotización, ticker/rango histórico o ticker de serie. Esta agrupación opera dentro de cada proceso. El motor de ticks utiliza goroutines, cancelación por contexto y agregación del último estado por símbolo.

```mermaid
flowchart LR
    C[Cliente] --> G[inf01: validación JWT]
    G --> A[API Gin]
    A --> Q[Servicio de cotizaciones]
    A --> H[Servicio histórico]
    A --> S[Servicio de series y estadísticas]
    Q --> R[(db04: Redis)]
    H --> R
    S --> M[(db03: MongoDB)]
    Q --> P[Adaptador Alpaca REST]
    H --> P
    S --> P
    W[Alpaca WebSocket] --> T[Motor de ticks]
    R -->|demanda ticks.*| T
    T -->|Pub/Sub ticks.TICKER| R
    R --> N[ms07 y ms13]
```

## 3. Configuración e instalación

### 3.1. Prerrequisitos y puertos

Para compilar, utilizar Go compatible con la versión `1.25.14` del módulo y acceso a sus dependencias. El modo falso permite operar sin credenciales externas. Redis habilita caché compartida y streaming; MongoDB proporciona persistencia duradera de barras diarias.

| Servicio | Puerto / referencia |
|---|---|
| HTTP ms03 | `8080` por defecto mediante `PUERTO` |
| Meta `make local` | `8113` por defecto |
| Redis | Definido por URL; convencionalmente `6379` |
| MongoDB | Definido por URL; convencionalmente `27017` |
| Salud en workflow CD | `http://127.0.0.1:8103/salud` |
| Alpaca | HTTPS para REST/OAuth2 y WSS para streaming |

### 3.2. Variables de entorno

| Variable | Predeterminado / efecto |
|---|---|
| `PUERTO` | `8080` |
| `GIN_MODE` | En la imagen, `release` |
| `PROVEEDOR_COTIZACIONES` | `alpaca`; alternativa `falso` |
| `REDIS_CACHE_URL` | Vacío: cachés locales en memoria y streaming apagado |
| `MONGO_URL` | Vacío: series en memoria; base predeterminada `mdb_mercado` si la URI no incluye base |
| `ALPACA_CLIENT_ID`, `ALPACA_CLIENT_SECRET` | OAuth2 client credentials; tienen prioridad si ambos están definidos |
| `ALPACA_AUTH_URL` | `https://authx.alpaca.markets` |
| `ALPACA_DATA_URL` | `https://data.alpaca.markets` |
| `ALPACA_API_KEY_ID`, `ALPACA_API_SECRET_KEY` | Alternativa con llaves API |
| `ALPACA_AUTENTICACION_BASICA` | `false`; si es `true`, las llaves API se envían con Basic en REST |
| `ALPACA_FEED` | `iex`; identifica la fuente de snapshots y barras |
| `COTIZACIONES_FRESCURA` | `10s`; edad de obtención que evita consultar al proveedor |
| `COTIZACIONES_TTL_RESPALDO` | `24h`; conservación de cotizaciones para respaldo |
| `PROVEEDOR_TIMEOUT` | `2s`; plazo de consulta de cotizaciones |
| `HISTORICO_TIMEOUT` | `5s`; plazo del histórico del gráfico |
| `SERIES_FRESCURA` | `1h`; intervalo mínimo entre sincronizaciones exitosas de barras por ticker y proceso |
| `STREAMING_HABILITADO` | `true`; además requiere Redis y credenciales o proveedor falso |
| `ALPACA_STREAM_URL` | Derivada del entorno de la URL de datos |
| `ALPACA_STREAM_FEED` | Hereda `ALPACA_FEED`; `test` permite el símbolo de prueba `FAKEPACA` |
| `STREAMING_TICKERS_FIJOS` | Vacío; símbolos separados por comas con prioridad de suscripción |
| `STREAMING_MAX_TICKERS` | `30` |
| `STREAMING_INTERVALO_PUBLICACION` | `250ms` |
| `STREAMING_INTERVALO_DEMANDA` | `2s` |
| `MONGO_URL_PRUEBAS` | Variable de pruebas para habilitar integración con MongoDB real |

Las duraciones configurables deben ser positivas y usar sintaxis Go, por ejemplo `10s`, `250ms` o `24h`. Los booleanos y el máximo de tickers se validan al arrancar. Si se configura el identificador OAuth2, las URL de autenticación y datos deben coincidir en entorno sandbox o producción.

Para sandbox se utilizan `https://authx.sandbox.alpaca.markets` y `https://data.sandbox.alpaca.markets`. Los secretos se inyectan desde el entorno o el mecanismo de secretos de despliegue, sin incluirlos en archivos versionados. La configuración por defecto corresponde al feed IEX; la respuesta identifica la fuente como `alpaca-iex` cuando se usa ese feed.

### 3.3. Ejecución local

Desde la raíz del repositorio, ejemplo PowerShell sin servicios externos:

```powershell
$env:PROVEEDOR_COTIZACIONES = 'falso'
$env:PUERTO = '8113'
$env:STREAMING_HABILITADO = 'false'
go run ./cmd/servidor
```

Con un entorno limpio, sin las URL de Redis y MongoDB, las cachés y series se mantienen en memoria. Su contenido se pierde al terminar el proceso.

```powershell
curl.exe -f http://localhost:8113/salud
curl.exe 'http://localhost:8113/cotizaciones?tickers=AAPL,MSFT'
curl.exe 'http://localhost:8113/historico/AAPL?rango=3M'
curl.exe 'http://localhost:8113/acciones/AAPL/indicadores?ventana=3M'
```

Para habilitar almacenamiento y streaming, definir las URL accesibles y reiniciar:

```powershell
$env:REDIS_CACHE_URL = 'redis://localhost:6379/0'
$env:MONGO_URL = 'mongodb://localhost:27017/mdb_mercado'
$env:STREAMING_HABILITADO = 'true'
go run ./cmd/servidor
```

Para Alpaca real, seleccionar `PROVEEDOR_COTIZACIONES=alpaca` y proporcionar sus credenciales mediante el entorno seguro. El proveedor falso genera datos de ejemplo y mueve precios en su streaming; sus valores no representan cotizaciones reales.

### 3.4. Docker

El [Dockerfile](Dockerfile) descarga módulos y compila con Go 1.25, `CGO_ENABLED=0`, `-trimpath` y símbolos reducidos. Ejecuta el binario en `distroless/static-debian12:nonroot`, con puerto 8080 y Gin en modo release.

```powershell
docker build -t acciones-ud/ms03:local .
docker run -d --name ms03 -p 127.0.0.1:8113:8080 -e PROVEEDOR_COTIZACIONES=falso -e STREAMING_HABILITADO=false acciones-ud/ms03:local

# Ejecución con configuración completa suministrada externamente
docker run -d --name ms03-integrado -p 127.0.0.1:8114:8080 --env-file <archivo-env-seguro> acciones-ud/ms03:local
```

Las URL deben ser accesibles desde el contenedor: usar DNS de una red Docker compartida o `host.docker.internal` para servicios del host en Docker Desktop. `localhost` dentro del contenedor identifica el contenedor. El Compose se administra desde inf04. La imagen de ejecución no incluye herramientas de shell; la inspección se realiza mediante logs, HTTP y herramientas externas.

## 4. Funcionamiento y persistencia

### 4.1. Cotizaciones

1. Normalizar símbolos a mayúsculas y eliminar espacios, vacíos y duplicados conservando orden.
2. Consultar la caché y separar símbolos ausentes o cuya fecha `obtenidoEn` supera la frescura.
3. Pedir los símbolos necesarios en una llamada de snapshots por lote, compartida con solicitudes concurrentes del mismo lote.
4. Normalizar datos, calcular spread y variación, asignar fecha de obtención y guardar con TTL de respaldo.
5. Ante fallo externo, servir lo conservado con `desactualizado=true`; los símbolos sin respaldo se reportan como no disponibles.

La frescura se mide desde la consulta al proveedor, no desde la hora del último trade. Una respuesta recién obtenida puede contener el último precio de una sesión cerrada. `precioEn` y `obtenidoEn` permiten distinguir ambas fechas.

El lote responde `200` cuando existe algún resultado utilizable, junto con `noEncontrados` y `noDisponibles`. Si el proveedor falla y no queda ninguna cotización utilizable, responde `503`. Un proveedor que responde sin un símbolo lo clasifica como no encontrado. Las respuestas individuales distinguen `404` y `503`.

Los precios se manejan con aritmética decimal. En HTTP se serializan precios y porcentajes como texto con dos decimales; bid/ask no positivos se representan como `null`. El adaptador de snapshots no asigna capitalización, de modo que ese campo queda `null` con Alpaca.

### 4.2. Histórico del gráfico

| Rango | Consulta al proveedor | Frescura en caché |
|---|---|---|
| `1D` | Barras de 5 minutos, búsqueda de cinco días y selección de la última sesión con datos | 1 minuto |
| `1S` | Barras de una hora, últimos siete días | 5 minutos |
| `1M` | Barras diarias, último mes calendario | 1 hora |
| `3M` | Barras diarias, últimos tres meses | 1 hora |
| `1A` | Barras diarias, último año | 1 hora |

El rango predeterminado es `1M`. Las barras intradía se filtran por intersección con 09:30–16:00 en `America/New_York`; el cálculo usa zona horaria y horario de verano. Este filtro utiliza esa franja fija, sin consultar el calendario de ms02. Las barras diarias no pasan por el filtro intradía.

El adaptador REST solicita precios ajustados por splits, páginas de hasta 10 000 barras y recorre hasta veinte páginas. El histórico se guarda por ticker/rango con respaldo de 24 horas. Si falla la renovación y existe caché, se responde con el histórico conservado marcado desactualizado; si el proveedor devuelve una serie vacía, se responde `404`.

Se calculan promedio de cierres, mínimo de mínimos, máximo de máximos, sus instantes, variación entre primer y último cierre, desviación muestral, volatilidad por intervalo y entropía normalizada.

### 4.3. Series diarias e indicadores

Las estadísticas del endpoint de indicadores utilizan ventanas de **sesiones**, distintas de los meses calendario del gráfico:

| Ventana | Número máximo de barras diarias |
|---|---|
| `1M` | 21 |
| `3M` | 63; valor predeterminado |
| `6M` | 126 |
| `1A` | 252 |

La primera sincronización solicita 550 días de historia. Las siguientes parten de la última barra guardada, incluida nuevamente para actualizar el día en curso. Cada barra se reemplaza o inserta por ticker y fecha. El plazo de consulta del servicio de series es de diez segundos; la frescura exitosa se recuerda en memoria por ticker.

Las estadísticas se calculan al consultar y no se almacenan como documentos separados:

- Media de cierres, varianza muestral con denominador `n−1` y desviación estándar.
- Volatilidad de rendimientos logarítmicos; anualización diaria multiplicando por `√252`.
- SMA de 20, 50 y 200 cierres sobre la historia disponible.
- Entropía de Shannon en bits y normalizada, usando agrupación por regla de Sturges.
- Rendimiento simple medio, cambio absoluto medio, rango relativo medio y volumen medio.

La aritmética estadística utiliza `float64` para raíces y logaritmos; se redondea al representar el resultado. Valores no definidos o con muestras insuficientes se expresan como `null`. Si falla el proveedor pero existen barras, se calcula sobre ellas y se marca desactualizado. Si el almacén o las series no permiten calcular, el endpoint conserva los indicadores de cotización y devuelve `estadisticas: null`.

### 4.4. Streaming

El motor inicia dentro del mismo proceso HTTP si hay Redis, streaming habilitado y proveedor utilizable. Detecta demanda mediante `PUBSUB CHANNELS ticks.*` cada dos segundos. Los consumidores deben utilizar suscripciones directas `SUBSCRIBE`; la detección no se basa en suscripciones por patrón.

Se priorizan tickers fijos y después los demandados ordenados alfabéticamente, hasta el máximo configurado. El motor ajusta altas y bajas en el proveedor y agrega trades/ofertas al último estado del símbolo. Publica únicamente símbolos modificados, por defecto cada 250 ms, y exige al menos un trade con precio positivo. Los trades anteriores al último conocido se ignoran.

```mermaid
sequenceDiagram
    participant C as ms07 o ms13
    participant R as Redis
    participant M as Motor ms03
    participant A as Alpaca WSS
    C->>R: SUBSCRIBE ticks.AAPL
    M->>R: PUBSUB CHANNELS ticks.*
    M->>A: Suscribir trades y ofertas AAPL
    A-->>M: Eventos normalizados
    M->>M: Agregar último estado por ticker
    M->>R: PUBLISH ticks.AAPL
    R-->>C: Tick JSON
```

Los ticks son mensajes efímeros: no se persisten individualmente ni actualizan automáticamente las claves REST de cotización. La publicación Redis no proporciona replay; la cotización HTTP sirve como consulta independiente del último dato disponible.

### 4.5. Almacenamiento

| Almacén | Contenido |
|---|---|
| Redis `cot:{ticker}` | Cotización normalizada y fecha de obtención; TTL configurable, por defecto 24 h |
| Redis `hist:{ticker}:{rango}` | Barras y resumen del gráfico; respaldo de 24 h |
| Redis canal `ticks.{ticker}` | Mensajes en vivo sin retención |
| MongoDB `mdb_mercado.barras_diarias` | `ticker`, `t`, apertura, máximo, mínimo, cierre y volumen |
| Memoria del proceso | Alternativas locales de caché/series, token OAuth2, estado y demanda de streaming |

MongoDB conserva precios como Decimal128. El índice único `ticker_t` sobre `(ticker, t)` protege identidad y soporta lecturas cronológicas. Se realizan escrituras por lotes con upsert. El código utiliza una colección ordinaria con índice compuesto; no declara una colección nativa de series temporales. La creación del índice se intenta en segundo plano al arrancar. La base se toma de la URI o usa `mdb_mercado` si no se especifica.

## 5. Comunicación e integraciones

### 5.1. Endpoints HTTP

| Método | Ruta directa | Función |
|---|---|---|
| GET | `/salud` | Estado del proceso y diagnóstico del streaming |
| GET | `/cotizaciones?tickers=AAPL,MSFT` | Lote de cotizaciones y símbolos sin resultado |
| GET | `/cotizaciones/{ticker}` | Cotización individual |
| GET | `/acciones/{ticker}/indicadores?ventana=3M` | Volumen, variación, capitalización y estadísticas diarias |
| GET | `/historico/{ticker}?rango=1M` | Barras, fuente y estadísticas del gráfico |
| GET | `/docs/openapi.json` | Contrato OpenAPI generado desde DTO |
| Navegador | `/docs/` | Swagger UI |

inf01 publica las consultas bajo el prefijo de API de la plataforma; la documentación se expone por su ruta de documentación de ms03. Los detalles de cuerpos y ejemplos se encuentran en [contratos.md](contratos.md) y en la especificación generada por [docs.go](internal/api/docs.go).

Los errores HTTP de negocio usan JSON con `error` y `mensaje`. El `503` de cotizaciones por lote añade `noDisponibles`. Este componente utiliza ese formato, no Problem Details.

### 5.2. Contrato de ticks

Los canales son `ticks.{ticker}`. El mensaje versión 1 contiene:

| Campo | Significado |
|---|---|
| `version`, `ticker` | Versión y símbolo normalizado |
| `precio`, `tamano` | Último precio y tamaño de trade; decimales serializados como texto |
| `bid`, `ask` | Última oferta conocida; `null` hasta disponer de valor positivo |
| `precioEn` | Marca temporal del último trade |
| `en` | Marca temporal del último evento incorporado |
| `fuente` | Proveedor y feed |

Los ticks conservan la precisión decimal del mensaje interno, a diferencia de los precios HTTP presentados con dos decimales. ms07 y ms13 son los consumidores identificados en el contrato. Las series diarias también ofrecen datos comunes para alertas y reportes mediante los mecanismos de acceso del entorno.

La implementación distribuye sus mensajes por Redis Pub/Sub y no contiene publicador, consumidor ni outbox RabbitMQ. La integración de eventos de este manual se limita al canal de ticks presente en el código.

### 5.3. Alpaca

- OAuth2: `POST /v1/oauth2/token` con `grant_type=client_credentials`.
- Snapshots: `GET /v2/stocks/snapshots` con símbolos y feed.
- Histórico: `GET /v2/stocks/{ticker}/bars` con intervalo, fechas, feed y ajuste por splits.
- Streaming: conexión WSS al entorno configurado y suscripción dinámica a trades/ofertas.

El token OAuth2 se almacena en memoria, se reutiliza hasta un minuto antes de su expiración y se protege con exclusión mutua. Se solicita anticipadamente al arrancar; si falla, la consulta posterior vuelve a intentarlo. Un `401` en consultas REST OAuth2 invalida el token y permite un reintento de autenticación. Los símbolos no se validan contra ms02: la disponibilidad final la determina el proveedor.

## 6. Seguridad y tolerancia a fallos

### 6.1. Controles

La validación del JWT público corresponde a inf01 mediante ms01. El router Gin no instala middleware propio de autenticación o autorización. El puerto directo del servicio debe limitarse a redes confiables y el acceso público pasar por el gateway.

- Los secretos de Alpaca, Redis y MongoDB se suministran por entorno; usar transporte HTTPS/WSS y conexiones seguras según el despliegue.
- Los tickers REST aceptan entre una y cinco letras A–Z y un máximo de cincuenta símbolos únicos por petición.
- Los tickers de streaming aceptan de uno a diez caracteres, letras y puntos, comenzando por letra; por ello admiten `BRK.B` y `FAKEPACA` aunque las consultas REST tengan una regla más estrecha.
- Rangos, ventanas, booleanos y duraciones se validan antes de ejecutar sus operaciones.
- El servidor establece `ReadHeaderTimeout=5s`; las llamadas externas usan contextos y plazos específicos.
- Gin Recovery recupera pánicos del transporte HTTP; el contenedor ejecuta como usuario no privilegiado.

La reducción de consumo externo proviene de caché, consultas por lotes, descargas incrementales y singleflight por proceso. No hay un limitador global de cuota REST en el código. Las réplicas deben dimensionarse considerando conexiones de streaming y límites de la cuenta Alpaca; el proceso libera su sesión al apagarse para permitir la reconexión del reemplazo.

### 6.2. Fallos y degradación

| Situación | Respuesta |
|---|---|
| Parámetro ausente, ticker, rango o ventana inválidos | `400` con código de error |
| Ticker sin cotización o histórico vacío | `404` en consulta individual |
| Proveedor caído con respaldo | `200` y `desactualizado=true` |
| Proveedor caído sin datos utilizables | `503` |
| Error de Redis en consultas | Advertencia y consulta externa; no cambia automáticamente a otra caché local |
| Fallo estadístico/MongoDB | Indicadores de cotización con `estadisticas: null`, si la cotización está disponible |
| Falta de credenciales | El proceso arranca; consultas sin respaldo fallan y streaming queda apagado |
| Desconexión WSS | Reconexión exponencial, de un segundo hasta un minuto |
| Fallo al consultar demanda | Se conservan las suscripciones actuales |
| Fallo al publicar ticks | Advertencia; mensajes efímeros sin reintento duradero |
| URL o configuración inválidas | Arranque abortado con error de configuración |

El apagado por SIGINT/SIGTERM concede diez segundos al cierre HTTP; después se cancelan tareas de streaming y se cierran conexiones Redis y MongoDB. Las consultas compartidas pueden continuar tras la cancelación del cliente, sujetas a su propio timeout.

## 7. Pruebas, operación y mantenimiento

### 7.1. Calidad y pruebas

El [Makefile](Makefile) define:

| Comando | Validación |
|---|---|
| `make build` | Compilación de paquetes |
| `make vet` | Análisis Go vet |
| `make staticcheck` | Staticcheck fijado en `v0.7.0` |
| `make lint` | golangci-lint `v2.12.0` y reglas configuradas |
| `make pruebas` | Pruebas, perfil y umbral global de cobertura del 80 % |
| `make calidad` | Todos los controles anteriores |
| `make integracion` | Construcción, servidor falso temporal y colección Newman |
| `make local` | Servidor falso en puerto 8113 por defecto |

Las metas con shell requieren herramientas POSIX, incluyendo `awk`, además de Node/npm para Newman. Para comprobaciones Go desde PowerShell:

```powershell
go build ./...
go vet ./...
go test ./...

# Perfil y consulta de cobertura
go test -coverpkg=./... -coverprofile=cobertura.out ./...
go tool cover -func=cobertura.out
```

El comando directo de cobertura muestra resultados; el umbral lo aplica `make pruebas`. Las pruebas cubren API, documentación, caché, proveedores, tokens, streaming, histórico, estadísticas y almacenes. Las integraciones con MongoDB real se habilitan con `MONGO_URL_PRUEBAS`; sin esa variable se omiten esos casos.

Para la colección contra un servidor ya iniciado:

```powershell
npx -y newman run postman/ms03-datos-mercado.postman_collection.json -e postman/local.postman_environment.json --env-var baseUrl=http://localhost:8113
```

[calidad.yml](.github/workflows/calidad.yml) utiliza la versión de Go del módulo, MongoDB 7.0 como servicio y ejecuta `make calidad` en PR hacia `main`. [cd.yml](.github/workflows/cd.yml) construye la imagen y recrea ms03 desde el Compose externo al publicar en `main`; verifica `/salud` hasta cuarenta veces cada tres segundos.

### 7.2. Monitoreo y logs

`/salud` devuelve `servicio`, `estado` y `streaming`. Cuando el motor está activo, incluye `conectado`, `suscritos`, `ultimoEvento`, `reconexiones` y, si existe, `ultimoError`. Con streaming apagado devuelve `streaming: null`. El endpoint no realiza pruebas activas de Redis, MongoDB ni de las consultas REST del proveedor y puede responder OK durante una degradación.

Los logs de aplicación usan slog en texto sobre stdout y Gin registra peticiones. Se incluyen consultas atendidas desde caché, símbolos consultados externamente, errores de proveedor, sincronización de barras, cambios de suscripción y reconexiones. Supervisar:

- Tasa de respuestas `503` y frecuencia de `desactualizado=true`.
- Conexión y último evento de streaming en relación con la sesión y demanda esperadas.
- Errores de caché, índice y persistencia de barras.
- Latencia externa, fallos OAuth2 y exceso de tickers demandados.

```powershell
curl.exe -f http://localhost:8113/salud
docker logs --tail 100 ms03

# Desde un cliente Redis con conexión autorizada
redis-cli SUBSCRIBE ticks.AAPL
```

### 7.3. Solución de problemas

| Síntoma | Comprobación y acción |
|---|---|
| Arranque rechaza configuración | Revisar booleanos, duraciones positivas, máximo y coherencia sandbox/producción |
| Cotizaciones devuelven 503 | Verificar credenciales, conectividad, token, feed y existencia de respaldo |
| REST externo responde 401 | Comprobar tipo de credencial; OAuth2 Broker y llaves Trading son mecanismos distintos |
| Datos marcados desactualizados | Revisar proveedor y fechas de obtención; el servicio está usando respaldo |
| `capitalizacion` es null | Corresponde a la traducción del snapshot Alpaca, que no asigna ese dato |
| `estadisticas` es null | Revisar barras disponibles, conexión MongoDB y sincronización externa |
| Falta SMA de 200 | Verificar cantidad de cierres disponibles en la historia almacenada |
| `streaming` es null | Revisar bandera de habilitación, Redis y credenciales/proveedor |
| Conexión WSS con reconexiones frecuentes | Revisar autenticación, entorno, permisos de feed y conexiones simultáneas de la cuenta |
| No hay ticks de un símbolo | Verificar suscripción directa, demanda, máximo y existencia de trades; no se publica precio sin trade válido |
| Símbolo demandado no entra | Los fijos tienen prioridad y el exceso se recorta según el máximo configurado |
| FAKEPACA falla en REST | El símbolo de prueba está admitido por el validador de streaming, no por el REST de cinco letras |
| Histórico intradía distinto de ms02 | Revisar barras del proveedor y filtro fijo de sesión de Nueva York; no hay consulta dinámica al calendario |
| Proceso sano pero precios inmóviles | Revisar sesión de mercado, fecha del último trade y estado real del proveedor; `/salud` no comprueba frescura REST |

### 7.4. Mantenimiento

Respaldar la colección de barras diarias y conservar el índice único `ticker_t`. Verificar su creación al desplegar, ya que un error de índice se registra como advertencia. El servicio puede reconstruir series desde el proveedor, sujeto a su acceso y disponibilidad; la caché Redis y los ticks no constituyen un archivo histórico duradero.

Mantener coherentes módulo, sumas, herramientas de calidad e imagen al cambiar dependencias. Probar cambios estadísticos con series deterministas y resultados de referencia. Validar conmutación entre entornos sin mezclar tokens o URL y coordinar el reemplazo de instancias que comparten cuenta de streaming. Evitar registrar claves, tokens o URL con credenciales en diagnósticos operativos.

**Verificación documental:** contenido basado en lectura del código, pruebas, contratos y configuración del repositorio. No se ejecutaron compilaciones, pruebas ni instalaciones durante la elaboración del manual.
