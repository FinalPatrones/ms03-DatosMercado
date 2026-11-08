package falso

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/ticks"
)

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func TestStreamFalsoEmiteParaLosSuscritos(t *testing.T) {
	p := ConDatosDeEjemplo().ConIntervaloStream(time.Millisecond)
	ctx := context.Background()
	s, err := p.Conectar(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Cerrar()
	if err := s.Suscribir(ctx, []string{"AAPL", "NUEVA"}, nil); err != nil {
		t.Fatal(err)
	}
	eventos, err := s.Leer(ctx)
	if err != nil || len(eventos) != 4 {
		t.Fatalf("eventos: %+v %v", eventos, err)
	}
	trade := eventos[1]
	if trade.Tipo != ticks.Trade || trade.Ticker != "AAPL" || trade.Fuente != "falso" {
		t.Fatalf("trade: %+v", trade)
	}
	// AAPL parte de su precio de ejemplo (227.48) y se mueve como mucho 5 centavos.
	if trade.Precio.LessThan(d("227.43")) || trade.Precio.GreaterThan(d("227.53")) {
		t.Fatalf("precio de AAPL: %s", trade.Precio)
	}
	if nueva := eventos[3]; nueva.Precio.LessThan(d("99.95")) || nueva.Precio.GreaterThan(d("100.05")) {
		t.Fatalf("un ticker desconocido parte de 100: %s", nueva.Precio)
	}

	_ = s.Suscribir(ctx, nil, []string{"AAPL", "NUEVA"})
	if eventos, _ := s.Leer(ctx); len(eventos) != 0 {
		t.Fatalf("sin suscritos no hay eventos: %+v", eventos)
	}
	cancelado, cancelar := context.WithCancel(ctx)
	cancelar()
	if _, err := s.Leer(cancelado); err == nil {
		t.Fatal("con el contexto cancelado debía fallar")
	}
}

func TestStreamFalsoNoBajaDeUnCentavo(t *testing.T) {
	p := Nuevo().ConIntervaloStream(time.Millisecond)
	s, _ := p.Conectar(context.Background())
	sf := s.(*sesionFalsa)
	sf.base["X"] = d("0.01")
	_ = s.Suscribir(context.Background(), []string{"X"}, nil)
	for range 20 {
		eventos, _ := s.Leer(context.Background())
		if !eventos[1].Precio.IsPositive() {
			t.Fatalf("precio no positivo: %s", eventos[1].Precio)
		}
	}
}

func TestStreamFalsoConectarFalla(t *testing.T) {
	p := Nuevo()
	p.FallarCon(errors.New("caído"))
	if _, err := p.Conectar(context.Background()); err == nil {
		t.Fatal("debía fallar")
	}
	p.FallarCon(nil)
	cancelado, cancelar := context.WithCancel(context.Background())
	cancelar()
	if _, err := p.Conectar(cancelado); err == nil {
		t.Fatal("con el contexto cancelado debía fallar")
	}
	s, err := p.Conectar(context.Background())
	if err != nil || s.(*sesionFalsa).intervalo != IntervaloStreamPorDefecto {
		t.Fatalf("intervalo por defecto: %v", err)
	}
}
