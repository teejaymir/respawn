// Reading query results that carry the total count of a paged list in every row.

package database

import (
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// totalColumnName is the column of the window function count(*) OVER () AS total.
const totalColumnName = "total"

// errNoTotalColumn: the query of CollectRowsWithTotal has no column total.
var errNoTotalColumn = errors.New("query has no column total")

// CollectRowsWithTotal reads every row into a T by column name (like pgx.RowToStructByName)
// and returns the rows and the total count from the column total – a paged list counts all
// matching rows in the same query with "count(*) OVER () AS total". T itself has no field for
// it. An empty page returns total 0, because there is no row to carry the count.
func CollectRowsWithTotal[T any](rows pgx.Rows) ([]T, int, error) {
	total := 0
	collected, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (T, error) {
		return pgx.RowToStructByName[T](rowWithoutTotal{CollectableRow: row, total: &total})
	})
	if err != nil {
		return nil, 0, err
	}
	return collected, total, nil
}

// rowWithoutTotal shows a row without its column total to pgx.RowToStructByName and scans that
// column into total on the side. A wrapper instead of a struct embedding T, because Go cannot
// embed a type parameter in a struct.
type rowWithoutTotal struct {
	pgx.CollectableRow
	total *int
}

// totalIndex returns the position of the column total among all columns (-1 = none).
func (row rowWithoutTotal) totalIndex() int {
	for index, field := range row.CollectableRow.FieldDescriptions() {
		if field.Name == totalColumnName {
			return index
		}
	}
	return -1
}

// FieldDescriptions returns every column except total.
func (row rowWithoutTotal) FieldDescriptions() []pgconn.FieldDescription {
	fields := row.CollectableRow.FieldDescriptions()
	index := row.totalIndex()
	if index < 0 {
		return fields
	}
	withoutTotal := make([]pgconn.FieldDescription, 0, len(fields)-1)
	withoutTotal = append(withoutTotal, fields[:index]...)
	return append(withoutTotal, fields[index+1:]...)
}

// Scan scans the columns into dest (every column except total) and total into row.total.
func (row rowWithoutTotal) Scan(dest ...any) error {
	index := row.totalIndex()
	if index < 0 {
		return errNoTotalColumn
	}
	withTotal := make([]any, 0, len(dest)+1)
	withTotal = append(withTotal, dest[:index]...)
	withTotal = append(withTotal, row.total)
	return row.CollectableRow.Scan(append(withTotal, dest[index:]...)...)
}
