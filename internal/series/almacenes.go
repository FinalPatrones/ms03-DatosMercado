package series

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/shopspring/decimal"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/FinalPatrones/ms03-DatosMercado/internal/historico"
)

// ColeccionBarras es la colección de db03 (mdb_mercado) con las barras diarias.
const ColeccionBarras = "barras_diarias"

// documento de una barra. Los precios van como Decimal128 para no perder
// precisión (ms07 y ms10 los leen igual).
type documento struct {
	Ticker   string          `bson:"ticker"`
	Hora     time.Time       `bson:"t"`
	Apertura bson.Decimal128 `bson:"apertura"`
	Maximo   bson.Decimal128 `bson:"maximo"`
	Minimo   bson.Decimal128 `bson:"minimo"`
	Cierre   bson.Decimal128 `bson:"cierre"`
	Volumen  int64           `bson:"volumen"`
}

func aDecimal128(d decimal.Decimal) (bson.Decimal128, error) {
	return bson.ParseDecimal128(d.String())
}

func deDecimal128(d bson.Decimal128) (decimal.Decimal, error) {
	return decimal.NewFromString(d.String())
}

// AlmacenMongo guarda las barras en db03.
type AlmacenMongo struct {
	col *mongo.Collection
}

// NuevoAlmacenMongo usa la colección barras_diarias de la base dada.
func NuevoAlmacenMongo(db *mongo.Database) *AlmacenMongo {
	return &AlmacenMongo{col: db.Collection(ColeccionBarras)}
}

// CrearIndices crea el índice único (ticker, t), que también sirve para leer en orden.
func (a *AlmacenMongo) CrearIndices(ctx context.Context) error {
	_, err := a.col.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "ticker", Value: 1}, {Key: "t", Value: 1}},
		Options: options.Index().SetUnique(true).SetName("ticker_t"),
	})
	return err
}

// Ultima devuelve la hora de la barra más reciente.
func (a *AlmacenMongo) Ultima(ctx context.Context, ticker string) (time.Time, bool, error) {
	var d documento
	err := a.col.FindOne(ctx, bson.D{{Key: "ticker", Value: ticker}},
		options.FindOne().SetSort(bson.D{{Key: "t", Value: -1}})).Decode(&d)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return d.Hora.UTC(), true, nil
}

// Guardar hace upsert de cada barra por (ticker, t) en una sola escritura.
func (a *AlmacenMongo) Guardar(ctx context.Context, ticker string, barras []historico.Barra) error {
	modelos := make([]mongo.WriteModel, 0, len(barras))
	for _, b := range barras {
		d, err := aDocumento(ticker, b)
		if err != nil {
			return err
		}
		modelos = append(modelos, mongo.NewReplaceOneModel().
			SetFilter(bson.D{{Key: "ticker", Value: ticker}, {Key: "t", Value: d.Hora}}).
			SetReplacement(d).SetUpsert(true))
	}
	if len(modelos) == 0 {
		return nil
	}
	_, err := a.col.BulkWrite(ctx, modelos, options.BulkWrite().SetOrdered(false))
	return err
}

// Leer devuelve las barras desde una hora en orden cronológico.
func (a *AlmacenMongo) Leer(ctx context.Context, ticker string, desde time.Time) ([]historico.Barra, error) {
	cursor, err := a.col.Find(ctx,
		bson.D{{Key: "ticker", Value: ticker}, {Key: "t", Value: bson.D{{Key: "$gte", Value: desde}}}},
		options.Find().SetSort(bson.D{{Key: "t", Value: 1}}))
	if err != nil {
		return nil, err
	}
	var docs []documento
	if err := cursor.All(ctx, &docs); err != nil {
		return nil, err
	}
	barras := make([]historico.Barra, 0, len(docs))
	for _, d := range docs {
		b, err := deDocumento(d)
		if err != nil {
			return nil, err
		}
		barras = append(barras, b)
	}
	return barras, nil
}

func aDocumento(ticker string, b historico.Barra) (documento, error) {
	d := documento{Ticker: ticker, Hora: b.Hora.UTC(), Volumen: b.Volumen}
	campos := []struct {
		origen  decimal.Decimal
		destino *bson.Decimal128
	}{{b.Apertura, &d.Apertura}, {b.Maximo, &d.Maximo}, {b.Minimo, &d.Minimo}, {b.Cierre, &d.Cierre}}
	for _, c := range campos {
		v, err := aDecimal128(c.origen)
		if err != nil {
			return documento{}, fmt.Errorf("precio %s: %w", c.origen, err)
		}
		*c.destino = v
	}
	return d, nil
}

func deDocumento(d documento) (historico.Barra, error) {
	b := historico.Barra{Hora: d.Hora.UTC(), Volumen: d.Volumen}
	campos := []struct {
		origen  bson.Decimal128
		destino *decimal.Decimal
	}{{d.Apertura, &b.Apertura}, {d.Maximo, &b.Maximo}, {d.Minimo, &b.Minimo}, {d.Cierre, &b.Cierre}}
	for _, c := range campos {
		v, err := deDecimal128(c.origen)
		if err != nil {
			return historico.Barra{}, fmt.Errorf("precio guardado %s: %w", c.origen, err)
		}
		*c.destino = v
	}
	return b, nil
}

// AlmacenMemoria guarda las barras en proceso (desarrollo local y pruebas).
type AlmacenMemoria struct {
	mu     sync.Mutex
	barras map[string]map[int64]historico.Barra
	// Escrituras cuenta las barras guardadas (para probar la descarga incremental).
	Escrituras int
}

// NuevoAlmacenMemoria crea un almacén vacío.
func NuevoAlmacenMemoria() *AlmacenMemoria {
	return &AlmacenMemoria{barras: map[string]map[int64]historico.Barra{}}
}

// Ultima devuelve la hora de la barra más reciente.
func (m *AlmacenMemoria) Ultima(_ context.Context, ticker string) (time.Time, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ultima time.Time
	for _, b := range m.barras[ticker] {
		if b.Hora.After(ultima) {
			ultima = b.Hora
		}
	}
	return ultima, !ultima.IsZero(), nil
}

// Guardar inserta o reemplaza por hora.
func (m *AlmacenMemoria) Guardar(_ context.Context, ticker string, barras []historico.Barra) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.barras[ticker] == nil {
		m.barras[ticker] = map[int64]historico.Barra{}
	}
	for _, b := range barras {
		m.barras[ticker][b.Hora.Unix()] = b
	}
	m.Escrituras += len(barras)
	return nil
}

// Leer devuelve las barras desde una hora en orden cronológico.
func (m *AlmacenMemoria) Leer(_ context.Context, ticker string, desde time.Time) ([]historico.Barra, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var salida []historico.Barra
	for _, b := range m.barras[ticker] {
		if !b.Hora.Before(desde) {
			salida = append(salida, b)
		}
	}
	sort.Slice(salida, func(i, j int) bool { return salida[i].Hora.Before(salida[j].Hora) })
	return salida, nil
}
