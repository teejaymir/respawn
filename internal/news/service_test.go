package news

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"respawn/web"
)

// TestInvalidInputIsNotSaved checks that invalid input comes back as field errors before the service
// touches the database (there is none here) and that nobody hears of a publication.
func TestInvalidInputIsNotSaved(t *testing.T) {
	service := NewService(nil, nil, slog.New(slog.DiscardHandler))
	service.Published.Add(func(context.Context, Post) error { t.Error("Published fired"); return nil })
	input := Input{Body: "Text", Status: StatusPublished, NotifiesOnPublish: true}
	_, createErr := service.Create(context.Background(), nil, input)
	_, _, updateErr := service.Update(context.Background(), nil, 1, time.Now(), input)
	for name, err := range map[string]error{"Create": createErr, "Update": updateErr} {
		var fieldErrors web.FieldErrors
		if !errors.As(err, &fieldErrors) || fieldErrors["title"] == "" {
			t.Errorf("%s: %v, want a field error at the title", name, err)
		}
	}
}

// TestFirePublished checks which saved posts are reported: only public ones with the switch on.
func TestFirePublished(t *testing.T) {
	past, future := time.Now().Add(-time.Minute), time.Now().Add(time.Hour)
	for _, test := range []struct {
		name string
		post Post
		want bool
	}{
		{"public", Post{PublishedAt: &past, NotifiesOnPublish: true}, true},
		{"public, switch off", Post{PublishedAt: &past}, false},
		{"scheduled", Post{PublishedAt: &future, NotifiesOnPublish: true}, false},
		{"draft", Post{NotifiesOnPublish: true}, false},
	} {
		service := NewService(nil, nil, slog.New(slog.DiscardHandler))
		hasFired := false
		service.Published.Add(func(context.Context, Post) error { hasFired = true; return nil })
		service.firePublished(context.Background(), test.post)
		if hasFired != test.want {
			t.Errorf("%s: fired = %v, want %v", test.name, hasFired, test.want)
		}
	}
}

// TestAnnouncedAt checks the question to the notifications: without one nothing was announced.
func TestAnnouncedAt(t *testing.T) {
	if moment, err := NewService(nil, nil, nil).AnnouncedAt(context.Background(), 1); moment != nil || err != nil {
		t.Errorf("without a lookup: %v, %v", moment, err)
	}
	announcedAt := time.Now()
	service := NewService(nil, func(_ context.Context, postID int64) (*time.Time, error) {
		if postID != 7 {
			t.Errorf("postID = %d, want 7", postID)
		}
		return &announcedAt, nil
	}, nil)
	if moment, err := service.AnnouncedAt(context.Background(), 7); moment != &announcedAt || err != nil {
		t.Errorf("with a lookup: %v, %v", moment, err)
	}
}
