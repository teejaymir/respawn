package database

// Tests for reading paged lists with the total count in every row, with a fake row.

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// fakeRow is a row with fixed columns and values for rowWithoutTotal, without a database.
type fakeRow struct {
	columnNames []string
	values      []any // int64 or string, one per column
}

// FieldDescriptions returns the columns by name.
func (row fakeRow) FieldDescriptions() []pgconn.FieldDescription {
	fields := make([]pgconn.FieldDescription, len(row.columnNames))
	for i, name := range row.columnNames {
		fields[i] = pgconn.FieldDescription{Name: name}
	}
	return fields
}

// Scan copies the values into the pointers of dest (*int64, *int or *string).
func (row fakeRow) Scan(dest ...any) error {
	if len(dest) != len(row.values) {
		return errors.New("wrong number of scan targets")
	}
	for i, target := range dest {
		switch typedTarget := target.(type) {
		case *int64:
			*typedTarget = row.values[i].(int64)
		case *int:
			*typedTarget = int(row.values[i].(int64))
		case *string:
			*typedTarget = row.values[i].(string)
		default:
			return errors.New("unexpected scan target")
		}
	}
	return nil
}

// Values is not used by RowToStructByName.
func (row fakeRow) Values() ([]any, error) { return row.values, nil }

// RawValues is not used by RowToStructByName.
func (row fakeRow) RawValues() [][]byte { return nil }

// listedThing is a row of a paged list without a field for the total.
type listedThing struct {
	ID   int64  `db:"id"`
	Name string `db:"name"`
}

// TestRowWithoutTotal checks that the column total – wherever it stands – goes into the
// total and the other columns into the struct by name.
func TestRowWithoutTotal(t *testing.T) {
	for _, columnNames := range [][]string{{"id", "name", "total"}, {"total", "id", "name"}, {"id", "total", "name"}} {
		values := map[string]any{"id": int64(7), "name": "Halle", "total": int64(42)}
		row := fakeRow{columnNames: columnNames}
		for _, name := range columnNames {
			row.values = append(row.values, values[name])
		}
		total := 0
		thing, err := pgx.RowToStructByName[listedThing](rowWithoutTotal{CollectableRow: row, total: &total})
		if err != nil {
			t.Fatalf("%v: %v", columnNames, err)
		}
		if thing != (listedThing{ID: 7, Name: "Halle"}) || total != 42 {
			t.Errorf("%v: got %+v and total %d, want {7 Halle} and 42", columnNames, thing, total)
		}
	}
}

// TestRowWithoutTotalMissingColumn checks that a query without the column total fails
// instead of reporting 0.
func TestRowWithoutTotalMissingColumn(t *testing.T) {
	row := fakeRow{columnNames: []string{"id", "name"}, values: []any{int64(7), "Halle"}}
	total := 0
	_, err := pgx.RowToStructByName[listedThing](rowWithoutTotal{CollectableRow: row, total: &total})
	if !errors.Is(err, errNoTotalColumn) {
		t.Errorf("got %v, want errNoTotalColumn", err)
	}
}
