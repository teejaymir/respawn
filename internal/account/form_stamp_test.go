package account

import (
	"strconv"
	"testing"
	"time"
)

// TestCheckFormStamp covers every outcome of the registration form stamp.
func TestCheckFormStamp(t *testing.T) {
	key := []byte("test key")
	shownAt := time.Unix(1_800_000_000, 0)
	stamp := newFormStamp(key, shownAt)
	futureStamp := newFormStamp(key, shownAt.Add(time.Hour))
	otherKeyStamp := newFormStamp([]byte("other key"), shownAt)
	forgedStamp := strconv.FormatInt(shownAt.Add(-time.Hour).Unix(), 10) + "." + "AAAA"

	tests := []struct {
		name  string
		stamp string
		now   time.Time
		want  formStampResult
	}{
		{"ok", stamp, shownAt.Add(10 * time.Second), formStampValid},
		{"exactly the minimum", stamp, shownAt.Add(registrationMinimumFillTime), formStampValid},
		{"too fast", stamp, shownAt.Add(time.Second), formStampTooFast},
		{"too old", stamp, shownAt.Add(registrationStampMaxAge + time.Second), formStampExpired},
		{"forged", forgedStamp, shownAt, formStampInvalid},
		{"signed with another key", otherKeyStamp, shownAt.Add(time.Minute), formStampInvalid},
		{"missing", "", shownAt.Add(time.Minute), formStampMissing},
		{"malformed", "no-separator", shownAt.Add(time.Minute), formStampInvalid},
		{"from the future", futureStamp, shownAt, formStampInvalid},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := checkFormStamp(key, test.stamp, test.now, registrationMinimumFillTime); got != test.want {
				t.Errorf("checkFormStamp = %v, want %v", got, test.want)
			}
		})
	}
}
