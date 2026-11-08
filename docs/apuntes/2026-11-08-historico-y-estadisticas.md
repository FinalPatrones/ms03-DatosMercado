# Histórico persistente y estadísticas del activo (S5-09)

8-nov-2026 · AUD-164 (épica AUD-92 EP-05) · HU-21 · RF-42 · CU-27 · rama `feat/ms03/historico/series-y-estadisticas`

## Qué se hizo

- **`internal/estadisticas`**: funciones puras de media, varianza muestral, desviación, rendimientos logarítmicos, volatilidad (del periodo y anualizada), medias móviles simples (20, 50 y 200), entropía de Shannon con la regla de Sturges y comportamiento medio (rendimiento simple medio, cambio absoluto medio, rango medio del día y volumen medio). Las fórmulas están documentadas en el paquete y en `contratos.md`.
- **`internal/series`**: barras diarias OHLCV en db03 (`mdb_mercado.barras_diarias`), con un documento por ticker y día, precios en Decimal128 e índice único `ticker_t`. Hay un adaptador MongoDB (driver oficial v2) y uno en memoria para usar sin `MONGO_URL`.
  - **Descarga incremental:** la primera vez se pide año y medio (para la SMA 200). Después se pide solo desde la última barra guardada, que se vuelve a pedir porque la del día cambia mientras el mercado está abierto.
  - A lo sumo una vez por hora y ticker (`SERIES_FRESCURA`). Las demás consultas solo leen db03, así que no se recalcula ni se descarga todo en cada consulta.
  - `singleflight` por ticker evita descargas duplicadas cuando llegan consultas simultáneas.
- **`GET /acciones/{ticker}/indicadores?ventana=1M|3M|6M|1A`**: además de lo que ya tenía, devuelve `estadisticas` de la ventana.
  - Si db03 o el proveedor fallan, los indicadores salen igual con `estadisticas: null`.
  - Si hay barras guardadas pero el proveedor falla, salen con `desactualizado: true`.
  - Una ventana inválida responde `400 ventana_invalida`.
- **`GET /historico/{ticker}`**: las estadísticas del rango suman `desviacion`, `volatilidadPct` (sin anualizar, porque el intervalo cambia con el rango) y `entropia` normalizada. Las usa el frontend en el detalle de la acción (AUD-201).

## Decisiones

1. **float64 para las estadísticas, decimal para los precios.** La raíz y el logaritmo no tienen aritmética decimal exacta. Los precios se guardan en Decimal128 y se sirven con 2 decimales; las estadísticas se redondean al serializar (2 decimales los precios, 4 la varianza, los porcentajes y la entropía).
2. **Varianza muestral (n − 1)**, igual que pandas por defecto. Es la que se usa para estimar la volatilidad de un activo a partir de una muestra.
3. **Entropía con la regla de Sturges** (k = ⌈log₂ m⌉ + 1 intervalos de igual ancho, igual que `numpy.histogram(bins=k)`). Una cantidad fija de intervalos haría incomparables ventanas de 21 y 252 sesiones. Se entrega en bits y normalizada (/ log₂ k) para comparar entre acciones.
4. **Las medias móviles usan toda la serie guardada**, no solo la ventana. Así la SMA 200 existe aunque se pidan 3 meses.
5. **Volatilidad anualizada con √252** solo en la serie diaria. En `/historico` el intervalo depende del rango (5 min, 1 h o 1 día), así que se entrega sin anualizar.
6. **Estadísticas dentro de `indicadores` y no en un endpoint nuevo**, porque el criterio de terminado de la tarea nombra esa ruta. Una falla de las series no tumba la cotización: `estadisticas` sale en `null`.

## Cómo se verificó

- **Contra pandas y numpy:** el script de abajo calcula las referencias sobre 60 cierres fijos y una ventana de 20. `TestCoincideConPandas` y `TestVentanaConHistoriaParaLasMediasMoviles` comprueban todas las estadísticas con una tolerancia relativa de 1e-8. Coincidieron a la primera, incluidos los intervalos de la entropía (7 y 6).
- `go build`, `go vet`, staticcheck 0.7.0 (sin hallazgos) y golangci-lint 2.12.0 (0 problemas).
- Pruebas: cobertura total del 94,9 % con MongoDB real (`MONGO_URL_PRUEBAS`, contenedor `mongo:7.0`) y del 89,3 % sin él. El workflow levanta `mongo:7.0` como servicio.
- **Integración:** ms03 compilado con el proveedor falso y `MONGO_URL=mongodb://…/mdb_mercado`.
  - Postman: 15 peticiones y 20 aserciones, 0 fallas. Se agregaron "Indicadores con estadísticas de 1 año" (que comprueba volatilidad anual = diaria × √252) y "Ventana inválida → 400".
  - En db03 quedaron 393 barras por ticker con Decimal128 y el índice `ticker_t`.
  - El log muestra `serie diaria sincronizada … incremental=false` en la primera consulta y ninguna descarga más dentro de la hora.

### Script de referencia (pandas 2, numpy 2)

```python
import numpy as np, pandas as pd
# Serie fija: 60 cierres de AAPL (ficticios pero realistas), máximos y mínimos alrededor.
c = [227.48,225.10,229.30,231.05,228.77,226.40,230.12,233.80,232.15,235.60,
     234.02,236.91,233.45,230.88,229.10,231.75,234.40,237.22,239.05,238.10,
     236.44,240.18,242.75,241.30,243.96,245.12,244.08,246.70,248.33,247.10,
     245.55,243.20,244.90,247.65,249.80,251.35,250.02,252.48,254.10,253.62,
     251.90,249.40,247.85,250.33,252.70,255.18,256.90,255.44,257.80,259.95,
     258.40,256.12,254.70,257.05,259.60,261.42,260.05,262.88,264.30,263.15]
h = [x*1.012 for x in c]; l = [x*0.991 for x in c]
v = [1_000_000 + 37_000*i for i in range(60)]
s = pd.Series(c)
r = np.log(s/s.shift(1)).dropna()
k = int(np.ceil(np.log2(len(r)))) + 1
cnt,_ = np.histogram(r, bins=k); p = cnt[cnt>0]/len(r); H = -(p*np.log2(p)).sum()
simple = (s/s.shift(1)-1).dropna()
print(f"media {s.mean():.10f}")
print(f"varianza {s.var():.10f}")
print(f"desviacion {s.std():.10f}")
print(f"volPeriodo {r.std():.10f}")
print(f"volAnual {r.std()*np.sqrt(252):.10f}")
print(f"sma20 {s.rolling(20).mean().iloc[-1]:.10f}")
print(f"sma50 {s.rolling(50).mean().iloc[-1]:.10f}")
print(f"k {k}")
print(f"entropia {H:.10f}")
print(f"entropiaNorm {H/np.log2(k):.10f}")
print(f"rendMedio {simple.mean():.10f}")
print(f"absMedio {simple.abs().mean():.10f}")
print(f"rangoMedio {((pd.Series(h)-pd.Series(l))/s).mean():.10f}")
print(f"volMedio {np.mean(v):.4f}")
# Ventana de los últimos 20 con historia completa para SMA
w = s.iloc[-20:]; rw = np.log(w/w.shift(1)).dropna(); kw=int(np.ceil(np.log2(len(rw))))+1
cw,_=np.histogram(rw,bins=kw); pw=cw[cw>0]/len(rw)
print(f"w20_media {w.mean():.10f} w20_var {w.var():.10f} w20_vol {rw.std():.10f} w20_k {kw} w20_H {-(pw*np.log2(pw)).sum():.10f}")
```

Salida (la que fijan las pruebas): `media 245.14`, `varianza 121.7152644068`, `desviacion 11.0324641131`, `volPeriodo 0.0091524050`, `volAnual 0.1452899259`, `sma20 256.756`, `sma50 248.1726`, `k 7`, `entropia 2.3936859064`, `entropiaNorm 0.8526481236`, `rendMedio 0.0025131544`, `absMedio 0.0087993301`, `rangoMedio 0.021`, `volMedio 2091500`; ventana de 20: `media 256.756`, `var 21.7732568421`, `vol 0.0078915019`, `k 6`, `H 1.8129452763`.

## Pendiente

- Precalentar las series de las acciones habilitadas (lista de ms02) para que la primera consulta no espere la descarga de año y medio.
- ms07 (S6-03): comparar contra `comportamiento` o leer `barras_diarias` con su usuario de solo lectura.
- Con Alpaca real, revisar el límite de 10 000 barras por página y la cuota del sandbox al precalentar muchas acciones.
