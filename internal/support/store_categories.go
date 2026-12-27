// Database access for the support categories and their order (positions 1…n in the column sort_order).

package support

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
)

// categoryColumns are the columns of Category; the number of tickets via join.
const categoryColumns = `support_categories.id, support_categories.name, support_categories.description,
	support_categories.is_active`

// categoryOrder sorts categories by their position (column sort_order), then name. Categories made
// before the order was set by dragging may share a number; the name and ID keep them in a fixed
// order until the first move or drag writes the positions 1…n.
const categoryOrder = ` ORDER BY support_categories.sort_order, lower(support_categories.name), support_categories.id`

// ListActiveCategories returns the categories offered when writing a ticket.
func (s *Store) ListActiveCategories(ctx context.Context) ([]Category, error) {
	rows, err := s.db.Query(ctx, `SELECT `+categoryColumns+`, 0 AS ticket_count FROM support_categories
		WHERE is_active`+categoryOrder)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Category])
}

// ListCategories returns all categories including the number of their tickets.
func (s *Store) ListCategories(ctx context.Context) ([]Category, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+categoryColumns+`, count(support_tickets.id) AS ticket_count
		FROM support_categories LEFT JOIN support_tickets ON support_tickets.category_id = support_categories.id
		GROUP BY support_categories.id`+categoryOrder)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Category])
}

// mapCategoryWriteError translates a duplicate name into ErrCategoryNameTaken.
func mapCategoryWriteError(err error) error {
	if database.IsUniqueViolation(err, "support_categories_name_key") {
		return ErrCategoryNameTaken
	}
	return err
}

// CreateCategory creates a category at the end of the list (check inputs beforehand with Validate);
// ErrCategoryNameTaken on a duplicate name, ErrTooManyCategories at maxCategoryCount.
func (s *Store) CreateCategory(ctx context.Context, input CategoryInput) (Category, error) {
	category := Category{Name: input.Name, Description: input.Description, IsActive: input.IsActive}
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the categories, so that two new ones cannot both take the last place or both pass the limit
		currentIDs, err := lockCategoriesInTx(ctx, tx)
		if err != nil {
			return err
		}
		if len(currentIDs) >= maxCategoryCount {
			return ErrTooManyCategories
		}
		// 2. Number the existing ones 1…n (old data may have gaps, repeats or a number near the column's
		//    limit of 999), so the new one fits behind them as n+1
		if err := saveCategoryPositionsInTx(ctx, tx, currentIDs); err != nil {
			return err
		}
		// 3. Insert at the end
		err = tx.QueryRow(ctx, `INSERT INTO support_categories (name, description, sort_order, is_active)
			VALUES ($1, $2, $3, $4) RETURNING id`, input.Name, input.Description, len(currentIDs)+1, input.IsActive).Scan(&category.ID)
		return mapCategoryWriteError(err)
	})
	if err != nil {
		return Category{}, err
	}
	return category, nil
}

// UpdateCategory saves name, description and active/inactive of a category – not its place, which
// only MoveCategory and ReorderCategories change; ErrCategoryNotFound or ErrCategoryNameTaken.
func (s *Store) UpdateCategory(ctx context.Context, id int64, input CategoryInput) (Category, error) {
	result, err := s.db.Exec(ctx, `UPDATE support_categories SET name = $2, description = $3, is_active = $4
		WHERE id = $1`, id, input.Name, input.Description, input.IsActive)
	if err != nil {
		return Category{}, mapCategoryWriteError(err)
	}
	if result.RowsAffected() == 0 {
		return Category{}, ErrCategoryNotFound
	}
	return Category{ID: id, Name: input.Name, Description: input.Description, IsActive: input.IsActive}, nil
}

// MoveCategory moves a category one place up (direction -1) or down (+1); at the very top or
// bottom nothing happens. ErrCategoryNotFound if it does not exist (anymore).
func (s *Store) MoveCategory(ctx context.Context, id int64, direction int) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Load the current order behind the lock and swap the two places
		categoryIDs, err := lockCategoriesInTx(ctx, tx)
		if err != nil {
			return err
		}
		currentIndex := slices.Index(categoryIDs, id)
		if currentIndex < 0 {
			return ErrCategoryNotFound
		}
		targetIndex := currentIndex + direction
		if targetIndex < 0 || targetIndex >= len(categoryIDs) {
			return nil // already at the very top or bottom
		}
		categoryIDs[currentIndex], categoryIDs[targetIndex] = categoryIDs[targetIndex], categoryIDs[currentIndex]

		// 2. Rewrite all positions
		return saveCategoryPositionsInTx(ctx, tx, categoryIDs)
	})
}

// ReorderCategories saves the order set by dragging. requestedIDs is the wish of the browser and
// therefore untrusted input:
//   - only IDs of categories that exist count (checked against the list loaded inside the
//     transaction, not against the request), each one once;
//   - categories the request does not name – one made while the page was open – follow in their
//     previous order, so none is lost or shuffled by a stale page.
func (s *Store) ReorderCategories(ctx context.Context, requestedIDs []int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Load the current categories in their current order
		currentIDs, err := lockCategoriesInTx(ctx, tx)
		if err != nil {
			return err
		}

		// 2. Requested categories first (existing ones only, no duplicates), then the rest as before
		orderedIDs := make([]int64, 0, len(currentIDs))
		for _, id := range requestedIDs {
			if slices.Contains(currentIDs, id) && !slices.Contains(orderedIDs, id) {
				orderedIDs = append(orderedIDs, id)
			}
		}
		for _, id := range currentIDs {
			if !slices.Contains(orderedIDs, id) {
				orderedIDs = append(orderedIDs, id)
			}
		}

		// 3. Rewrite all positions
		return saveCategoryPositionsInTx(ctx, tx, orderedIDs)
	})
}

// saveCategoryPositionsInTx gives the categories the positions 1…n in the order of categoryIDs.
func saveCategoryPositionsInTx(ctx context.Context, tx pgx.Tx, categoryIDs []int64) error {
	_, err := tx.Exec(ctx, `
		UPDATE support_categories SET sort_order = requested.position::int
		FROM unnest($1::bigint[]) WITH ORDINALITY AS requested(category_id, position)
		WHERE support_categories.id = requested.category_id`, categoryIDs)
	return err
}

// DeleteCategory deletes a category; its tickets remain without a category (ON DELETE
// SET NULL in migration 0016_support). ErrCategoryNotFound if it does not exist.
func (s *Store) DeleteCategory(ctx context.Context, id int64) (Category, error) {
	var category Category
	err := s.db.QueryRow(ctx, `DELETE FROM support_categories WHERE id = $1 RETURNING id, name`, id).
		Scan(&category.ID, &category.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return Category{}, ErrCategoryNotFound
	}
	return category, err
}
