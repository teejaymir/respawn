package secrets

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// sealedValue is the content that the tests below seal.
type sealedValue struct {
	Name   string `json:"name"`
	Secret []byte `json:"secret"`
}

// TestFormSeal checks that a field comes back unchanged for its lifetime, and that everything else is refused.
func TestFormSeal(t *testing.T) {
	box := newTestBox(t, 1)
	const lifetime = 10 * time.Minute
	seal := NewFormSeal(box, "test form", lifetime)
	started := time.Unix(1_800_000_000, 0)
	value := sealedValue{Name: "Ümläut <b>", Secret: []byte("pass\xffword\x00")} // bytes that are no UTF-8 have to survive
	sealed, err := seal.Seal(started, value)
	if err != nil {
		t.Fatal(err)
	}
	content, err := box.Decrypt(sealed)
	if err != nil {
		t.Fatal(err)
	}
	encrypt := func(plaintext string) string {
		ciphertext, err := box.Encrypt(plaintext)
		if err != nil {
			t.Fatal(err)
		}
		return ciphertext
	}
	otherPurpose, err := NewFormSeal(box, "another form", lifetime).Seal(started, value)
	if err != nil {
		t.Fatal(err)
	}
	otherKey, err := NewFormSeal(newTestBox(t, 2), "test form", lifetime).Seal(started, value)
	if err != nil {
		t.Fatal(err)
	}
	withoutContent, err := json.Marshal(map[string]any{"purpose": "test form", "expires_at": started.Add(lifetime)})
	if err != nil {
		t.Fatal(err)
	}
	changed := []byte(sealed)
	changed[len(changed)/2] ^= 1

	for _, testCase := range []struct {
		name    string
		sealed  string
		elapsed time.Duration
		want    error
	}{
		{"valid", sealed, 0, nil},
		{"valid until the last second", sealed, lifetime - time.Second, nil},
		{"with a little space", encrypt(" " + content), 0, nil},
		{"expired", sealed, lifetime, ErrInvalid},
		{"changed", string(changed), 0, ErrInvalid},
		{"cut off", sealed[:len(sealed)/2], 0, ErrInvalid},
		{"another purpose", otherPurpose, 0, ErrInvalid},
		{"another key", otherKey, 0, ErrInvalid},
		{"another secret with the same key", encrypt("smtp password"), 0, ErrInvalid},
		{"without content", encrypt(string(withoutContent)), 0, ErrInvalid},
		{"empty", "", 0, ErrInvalid},
		{"too long", encrypt(strings.Repeat(" ", maxSealedLength) + content), 0, ErrInvalid},
	} {
		var opened sealedValue
		err := seal.Open(started.Add(testCase.elapsed), testCase.sealed, &opened)
		if !errors.Is(err, testCase.want) {
			t.Errorf("%s: Open = %v, want %v", testCase.name, err, testCase.want)
		}
		if err == nil && (opened.Name != value.Name || string(opened.Secret) != string(value.Secret)) {
			t.Errorf("%s: Open returned %q, want %q", testCase.name, opened, value)
		}
	}
	if strings.Contains(sealed, "Secret") || strings.Contains(sealed, "pass") {
		t.Errorf("the field shows what is in it: %s", sealed)
	}
}

// TestFormSealLimits checks that nothing is sealed that would not come back: too much content, or anything at all without a key.
func TestFormSealLimits(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	if _, err := NewFormSeal(newTestBox(t, 1), "test form", time.Minute).Seal(now, strings.Repeat("a", maxSealedLength)); !errors.Is(err, errTooLongToSeal) {
		t.Errorf("too much content: Seal = %v, want %v", err, errTooLongToSeal)
	}
	withoutKey := NewFormSeal(nil, "test form", time.Minute)
	if _, err := withoutKey.Seal(now, "content"); !errors.Is(err, ErrNoKey) {
		t.Errorf("without a key: Seal = %v, want %v", err, ErrNoKey)
	}
	if err := withoutKey.Open(now, "content", new(string)); !errors.Is(err, ErrInvalid) {
		t.Errorf("without a key: Open = %v, want %v", err, ErrInvalid)
	}
}

// TestKeyOrRandom checks that a configured key is kept and a missing one is replaced by another one every time.
func TestKeyOrRandom(t *testing.T) {
	key := DeriveKey([]byte("secret"), "test")
	if got := KeyOrRandom(key); string(got) != string(key) {
		t.Error("KeyOrRandom changed a configured key")
	}
	first, second := KeyOrRandom(nil), KeyOrRandom(nil)
	if len(first) != keyLengthBytes || string(first) == string(second) {
		t.Errorf("KeyOrRandom(nil) returned %d bytes, the same again: %t", len(first), string(first) == string(second))
	}
}
