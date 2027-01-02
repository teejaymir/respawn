// Tests for storing hashed passwords.

package auth

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"respawn/internal/database"
)

// TestSetLocalPasswordRefusesEmptyHash checks that an empty hash never reaches the database: stored as ” it
// would count as a password nobody can enter.
func TestSetLocalPasswordRefusesEmptyHash(t *testing.T) {
	if err := setLocalPassword(context.Background(), refusingQuerier{t: t}, 1, PasswordHash{}, WaivedPasswordProof()); err == nil {
		t.Error("an empty hash was accepted")
	}
}

// refusingQuerier is a database that must not be asked.
type refusingQuerier struct {
	database.Querier
	t *testing.T
}

// Exec reports the forbidden statement.
func (querier refusingQuerier) Exec(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
	querier.t.Errorf("statement sent: %s", sql)
	return pgconn.NewCommandTag("UPDATE 1"), nil
}

// TestPasswordMatches checks that only the very password that was stored matches its hash. bcrypt alone would also take one that
// goes on after 72 bytes, or that is repeated with NUL bytes in between (#304).
func TestPasswordMatches(t *testing.T) {
	const short = "Geräusch123"
	longest := strings.Repeat("ü", 36) // 72 bytes
	for _, testCase := range []struct {
		name, stored, typed string
		want                bool
	}{
		{"the same", short, short, true},
		{"another one", short, "Geraeusch123", false},
		{"repeated once, within 72 bytes", short, short + "\x00" + short, false},
		{"repeated with NUL bytes", short, strings.Repeat(short+"\x00", 10), false},
		{"repeated beyond every limit", short, strings.Repeat(short+"\x00", 20000), false},
		{"with a NUL byte at the end", short, short + "\x00", false},
		{"72 bytes", longest, longest, true},
		{"72 bytes and one more", longest, longest + "x", false},
	} {
		hash, err := HashPassword(context.Background(), testCase.stored)
		if err != nil {
			t.Fatalf("%s: hashing: %v", testCase.name, err)
		}
		if isMatch, err := passwordMatches(context.Background(), hash.hash, testCase.typed); err != nil || isMatch != testCase.want {
			t.Errorf("%s: passwordMatches = %v, %v, want %v", testCase.name, isMatch, err, testCase.want)
		}
	}
}

// TestHashPasswordRefusesUnhashable checks that no hash comes into being that its password would not match any more.
func TestHashPasswordRefusesUnhashable(t *testing.T) {
	for _, password := range []string{"", "passwort\x00123", strings.Repeat("a", 73)} {
		if hash, err := HashPassword(context.Background(), password); !hash.IsEmpty() || !errors.Is(err, errUnhashablePassword) {
			t.Errorf("%q: hash %v, error %v, want %v", password, hash, err, errUnhashablePassword)
		}
	}
}
