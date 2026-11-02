package cotizaciones

import (
	"errors"
	"fmt"
	"strings"
)

// MaxTickersPorPeticion limita el tamaño de un lote.
const MaxTickersPorPeticion = 50

var (
	// ErrSinTickers: la petición no trae ningún ticker.
	ErrSinTickers = errors.New("no se indicó ningún ticker")
	// ErrDemasiadosTickers: el lote supera MaxTickersPorPeticion.
	ErrDemasiadosTickers = fmt.Errorf("se permiten como máximo %d tickers por petición", MaxTickersPorPeticion)
)

// TickersInvalidosError lista los tickers que no cumplen el formato.
type TickersInvalidosError struct {
	Tickers []string
}

func (e *TickersInvalidosError) Error() string {
	return fmt.Sprintf("tickers inválidos (solo letras, de 1 a 5): %s", strings.Join(e.Tickers, ", "))
}

// NormalizarTickers pasa a mayúsculas, quita espacios, vacíos y repetidos
// (conservando el orden) y valida el formato y la cantidad.
func NormalizarTickers(entrada []string) ([]string, error) {
	vistos := make(map[string]bool, len(entrada))
	tickers := make([]string, 0, len(entrada))
	var invalidos []string
	for _, crudo := range entrada {
		t := strings.ToUpper(strings.TrimSpace(crudo))
		if t == "" || vistos[t] {
			continue
		}
		vistos[t] = true
		if !tickerValido(t) {
			invalidos = append(invalidos, crudo)
			continue
		}
		tickers = append(tickers, t)
	}
	if len(invalidos) > 0 {
		return nil, &TickersInvalidosError{Tickers: invalidos}
	}
	if len(tickers) == 0 {
		return nil, ErrSinTickers
	}
	if len(tickers) > MaxTickersPorPeticion {
		return nil, ErrDemasiadosTickers
	}
	return tickers, nil
}

// tickerValido: solo letras A-Z, de 1 a 5 caracteres (ya en mayúsculas).
func tickerValido(t string) bool {
	if len(t) < 1 || len(t) > 5 {
		return false
	}
	for _, r := range t {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return true
}
