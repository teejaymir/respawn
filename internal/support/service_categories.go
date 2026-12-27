// The part of the service for the category management.

package support

import (
	"context"
	"errors"

	"respawn/internal/messages"
	"respawn/web"
)

// ListCategories returns all categories in their order, also inactive ones, with the number of their tickets.
func (s *Service) ListCategories(ctx context.Context) ([]Category, error) {
	return s.store.ListCategories(ctx)
}

// CreateCategory creates a category at the end of the list. What is invalid comes back as web.FieldErrors,
// also a name that is taken and a list that is full.
func (s *Service) CreateCategory(ctx context.Context, input CategoryInput) (Category, error) {
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return Category{}, web.FieldErrors(fieldErrors)
	}
	category, err := s.store.CreateCategory(ctx, input)
	return category, categoryFieldErrorOf(err)
}

// UpdateCategory saves name, description and active/inactive of a category, not its place. Errors as in
// CreateCategory, ErrCategoryNotFound if it does not exist (anymore).
func (s *Service) UpdateCategory(ctx context.Context, categoryID int64, input CategoryInput) (Category, error) {
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return Category{}, web.FieldErrors(fieldErrors)
	}
	category, err := s.store.UpdateCategory(ctx, categoryID, input)
	return category, categoryFieldErrorOf(err)
}

// categoryFieldErrorOf turns what only shows up when saving into an error at the name; every other error,
// also nil, stays as it is.
func categoryFieldErrorOf(err error) error {
	switch {
	case errors.Is(err, ErrCategoryNameTaken):
		return web.FieldErrors{"name": messages.Text("support.category_name_taken")}
	case errors.Is(err, ErrTooManyCategories):
		return web.FieldErrors{"name": messages.TextWith("support.category_limit_reached", maxCategoryCount)}
	}
	return err
}

// MoveCategory moves a category one place up (direction -1) or down (+1); at the very top or bottom nothing
// happens. ErrCategoryNotFound if it does not exist (anymore).
func (s *Service) MoveCategory(ctx context.Context, categoryID int64, direction int) error {
	return s.store.MoveCategory(ctx, categoryID, direction)
}

// ReorderCategories saves the order set by dragging; unknown IDs are ignored, categories that are not named
// follow in their previous order.
func (s *Service) ReorderCategories(ctx context.Context, requestedIDs []int64) error {
	return s.store.ReorderCategories(ctx, requestedIDs)
}

// DeleteCategory deletes a category and returns it; its tickets remain without a category.
// ErrCategoryNotFound if it does not exist (anymore).
func (s *Service) DeleteCategory(ctx context.Context, categoryID int64) (Category, error) {
	return s.store.DeleteCategory(ctx, categoryID)
}
