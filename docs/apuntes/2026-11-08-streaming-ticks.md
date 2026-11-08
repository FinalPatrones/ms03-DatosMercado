# 2026-11-08 · Streaming de ticks a `ticks.{ticker}` (HU-23)

Rama `feat/ms03/streaming/ticks-redis`. Desbloquea a ms13 (Gateway tiempo real) y a las alertas de ms07.

## Decisiones

1. **Autenticación del WebSocket con Bearer.** Se probó contra `wss://stream.data.sandbox.alpaca.markets` con el token OAuth2 de las credenciales de la Broker API (las de ms05):
   - cabecera `Authorization: Bearer <token>` en el *handshake* → `connected` + `authenticated`;
   - mensaje `{"action":"auth","key":"oauth","secret":<token>}` → `402 auth failed`;
   - mensaje `auth` con `client_id`/`client_secret` → `402 auth failed`.

   Se usa la cabecera. Las llaves de la Trading API (si algún día se usan) van por el mensaje `auth`.
2. **Feed `test` para probar con el mercado cerrado.** `wss://…/v2/test` con el símbolo `FAKEPACA` responde trades y ofertas a toda hora (verificado un domingo). Se expone como `ALPACA_STREAM_FEED=test`; por eso el validador de tickers del streaming acepta de 1 a 10 letras y punto, no solo de 1 a 5 como el REST.
3. **Suscripción según la demanda, sin contrato nuevo.** ms03 consulta cada 2 s `PUBSUB CHANNELS ticks.*` en db04: los canales con al menos un suscriptor son los tickers que alguien está mirando (ms13 por los navegadores, ms07 por las alertas). Así no se gasta el tope de símbolos del plan en acciones que nadie mira, y ms13 no necesita avisarle nada a ms03: le basta con `SUBSCRIBE ticks.{ticker}`. Consecuencia: un `PSUBSCRIBE ticks.*` no cuenta como demanda (documentado en `contratos.md`).
4. **Agregación de 250 ms.** Alpaca manda muchas ofertas por segundo; el agregador guarda el último estado por ticker y publica como mucho un mensaje por ticker y por intervalo. Un ticker sin trades todavía no se publica (el mensaje siempre lleva `precio`).
5. **Reconexión con espera exponencial** (1 s → 1 min). Los errores 405 (límite de símbolos) y 410 son avisos y no tumban la sesión; 401/402/404/406/500 reconectan. Si db04 no responde a la demanda, se conservan las suscripciones actuales.
6. **Apagado ordenado.** `main` atiende SIGTERM y cierra la sesión: Alpaca admite una sola conexión de streaming por cuenta y, al recrear el contenedor en el CD, el viejo debe soltarla (si no, el nuevo recibe 406 hasta que caduque).
7. **`coder/websocket` en lugar del SDK de Alpaca.** El SDK de Go autentica con llaves; con OAuth2 de la Broker API hay que poner la cabecera a mano, y el protocolo es pequeño (JSON en lotes).

## Verificación

- `make calidad`: build, vet, staticcheck y golangci-lint sin hallazgos; pruebas con `-race` y cobertura total de 94,5 %.
- Postman (`make integracion`, proveedor falso): 13 peticiones, 17 aserciones, 0 fallos. La de `/salud` ahora exige el campo `streaming`.
- De punta a punta: binario real con las credenciales de Infisical `/ms03`, `ALPACA_STREAM_FEED=test`, Redis 7 real y `redis-cli SUBSCRIBE ticks.FAKEPACA`. ms03 detectó la demanda en 2 s, se suscribió en Alpaca y publicó:
  `{"version":1,"ticker":"FAKEPACA","precio":"134.56","tamano":"3","bid":"133.85","ask":"135.77",…,"fuente":"alpaca-test"}`.
  `docker stop` apagó el servicio en 0,9 s.

## Pendiente

- Con el mercado abierto en la VPS: confirmar ticks de IEX y el límite real de símbolos de la cuenta del sandbox.
- AUD-197: actualizar `cot:{ticker}` con cada trade (hoy solo Pub/Sub).
