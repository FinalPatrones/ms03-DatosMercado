package alpaca

import (
	"context"
	"net/url"
	"strconv"
	"time"

	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/historico"
)

// maxPaginas evita un bucle sin fin si Alpaca devolviera siempre otra página.
const maxPaginas = 20

type barraAlpaca struct {
	Hora     time.Time       `json:"t"`
	Apertura decimal.Decimal `json:"o"`
	Maximo   decimal.Decimal `json:"h"`
	Minimo   decimal.Decimal `json:"l"`
	Cierre   decimal.Decimal `json:"c"`
	Volumen  decimal.Decimal `json:"v"`
}

type respuestaBarras struct {
	Barras    []barraAlpaca `json:"bars"`
	Siguiente *string       `json:"next_page_token"`
}

// Barras consulta GET /v2/stocks/{ticker}/bars y sigue la paginación.
// Los precios se ajustan por splits para que la serie sea comparable.
func (p *Proveedor) Barras(ctx context.Context, ticker string, intervalo historico.Intervalo, desde, hasta time.Time) (historico.Serie, error) {
	consulta := url.Values{}
	consulta.Set("timeframe", string(intervalo))
	consulta.Set("start", desde.UTC().Format(time.RFC3339))
	consulta.Set("end", hasta.UTC().Format(time.RFC3339))
	consulta.Set("feed", p.cfg.Feed)
	consulta.Set("adjustment", "split")
	consulta.Set("limit", strconv.Itoa(10000))

	serie := historico.Serie{Fuente: p.fuente()}
	ruta := "/v2/stocks/" + url.PathEscape(ticker) + "/bars"
	for range maxPaginas {
		var r respuestaBarras
		if err := p.get(ctx, ruta, consulta, &r); err != nil {
			return historico.Serie{}, err
		}
		for _, b := range r.Barras {
			serie.Barras = append(serie.Barras, historico.Barra{
				Hora: b.Hora, Apertura: b.Apertura, Maximo: b.Maximo, Minimo: b.Minimo,
				Cierre: b.Cierre, Volumen: b.Volumen.IntPart(),
			})
		}
		if r.Siguiente == nil || *r.Siguiente == "" {
			break
		}
		consulta.Set("page_token", *r.Siguiente)
	}
	return serie, nil
}
