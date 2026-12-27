package secrets

import (
	"bytes"
	"errors"
	"testing"
)

// newTestBox builds a box whose key consists of one repeated byte.
func newTestBox(t *testing.T, keyByte byte) *Box {
	t.Helper()
	box, err := New(bytes.Repeat([]byte{keyByte}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return box
}

// TestRoundTrip checks that encrypted text decrypts to the original, including empty text.
func TestRoundTrip(t *testing.T) {
	box := newTestBox(t, 1)
	for _, plaintext := range []string{"super-geheim", "", "ümläut ✓"} {
		encrypted, err := box.Encrypt(plaintext)
		if err != nil {
			t.Fatal(err)
		}
		decrypted, err := box.Decrypt(encrypted)
		if err != nil || decrypted != plaintext {
			t.Errorf("round trip of %q: got %q, %v", plaintext, decrypted, err)
		}
	}
}

// TestTamperedCiphertext checks that a changed ciphertext and garbage are rejected.
func TestTamperedCiphertext(t *testing.T) {
	box := newTestBox(t, 1)
	encrypted, _ := box.Encrypt("secret")
	tampered := []byte(encrypted)
	if tampered[len(tampered)-2] == 'A' {
		tampered[len(tampered)-2] = 'B'
	} else {
		tampered[len(tampered)-2] = 'A'
	}
	if _, err := box.Decrypt(string(tampered)); !errors.Is(err, ErrInvalid) {
		t.Errorf("tampered: err = %v, want ErrInvalid", err)
	}
	for _, garbage := range []string{"", "%%%", "AAAA"} {
		if _, err := box.Decrypt(garbage); !errors.Is(err, ErrInvalid) {
			t.Errorf("garbage %q: err = %v, want ErrInvalid", garbage, err)
		}
	}
}

// TestOtherKey checks that a different key cannot decrypt.
func TestOtherKey(t *testing.T) {
	encrypted, _ := newTestBox(t, 1).Encrypt("secret")
	if _, err := newTestBox(t, 2).Decrypt(encrypted); !errors.Is(err, ErrInvalid) {
		t.Errorf("err = %v, want ErrInvalid", err)
	}
}

// TestNilBox checks that a missing key is reported, not a panic.
func TestNilBox(t *testing.T) {
	box, err := New(nil)
	if err != nil || box != nil {
		t.Fatalf("New(nil) = %v, %v", box, err)
	}
	if box.IsAvailable() {
		t.Error("nil box must not be available")
	}
	if _, err := box.Encrypt("x"); !errors.Is(err, ErrNoKey) {
		t.Errorf("Encrypt err = %v, want ErrNoKey", err)
	}
	if _, err := box.Decrypt("x"); !errors.Is(err, ErrNoKey) {
		t.Errorf("Decrypt err = %v, want ErrNoKey", err)
	}
}

// TestWrongKeyLength checks that a key of the wrong size is an error.
func TestWrongKeyLength(t *testing.T) {
	if _, err := New([]byte("short")); err == nil {
		t.Error("short key must be an error")
	}
}

// TestNonceDiffers checks that the same text encrypts differently each time.
func TestNonceDiffers(t *testing.T) {
	box := newTestBox(t, 1)
	first, _ := box.Encrypt("same")
	second, _ := box.Encrypt("same")
	if first == second {
		t.Error("two encryptions of the same text must differ")
	}
}

// TestOptionalSecrets checks that an empty secret is stored as an empty column (also without
// a key) and that other values make the round trip.
func TestOptionalSecrets(t *testing.T) {
	var noBox *Box
	if encrypted, err := noBox.EncryptOptional(""); encrypted != "" || err != nil {
		t.Errorf("empty secret without key: got %q, %v", encrypted, err)
	}
	if decrypted, err := noBox.DecryptOptional(""); decrypted != "" || err != nil {
		t.Errorf("empty column without key: got %q, %v", decrypted, err)
	}
	if _, err := noBox.EncryptOptional("secret"); !errors.Is(err, ErrNoKey) {
		t.Errorf("secret without key: expected ErrNoKey, got %v", err)
	}

	box := newTestBox(t, 1)
	encrypted, err := box.EncryptOptional("secret")
	if err != nil || encrypted == "" {
		t.Fatalf("EncryptOptional: %q, %v", encrypted, err)
	}
	if decrypted, err := box.DecryptOptional(encrypted); decrypted != "secret" || err != nil {
		t.Errorf("round trip: got %q, %v", decrypted, err)
	}
	if _, err := newTestBox(t, 2).DecryptOptional(encrypted); !errors.Is(err, ErrInvalid) {
		t.Errorf("other key: expected ErrInvalid, got %v", err)
	}
}

// TestDecideReplacement checks the rule "keep, replace or remove" of settings forms.
func TestDecideReplacement(t *testing.T) {
	box := newTestBox(t, 1)
	var noBox *Box
	testCases := []struct {
		description       string
		box               *Box
		stored, entered   string
		keepsStored       bool
		wantSecret        string
		wantShouldReplace bool
		wantErr           error
	}{
		{"empty field keeps the stored secret", box, "old", "", true, "old", false, nil},
		{"entered secret replaces it", box, "old", "new", true, "new", true, nil},
		{"entered secret wins over removing", box, "old", "new", false, "new", true, nil},
		{"remove (checkbox or new target)", box, "old", "", false, "", true, nil},
		{"remove an unreadable secret (empty in memory)", box, "", "", false, "", true, nil},
		{"nothing stored, nothing entered", box, "", "", true, "", false, nil},
		{"without key nothing can be entered", noBox, "", "new", true, "", false, ErrNoKey},
		{"without key removing still works", noBox, "", "", false, "", true, nil},
	}
	for _, testCase := range testCases {
		secret, shouldReplace, err := testCase.box.DecideReplacement(testCase.stored, testCase.entered, testCase.keepsStored)
		if secret != testCase.wantSecret || shouldReplace != testCase.wantShouldReplace || !errors.Is(err, testCase.wantErr) {
			t.Errorf("%s: got %q, %v, %v; want %q, %v, %v", testCase.description, secret, shouldReplace, err,
				testCase.wantSecret, testCase.wantShouldReplace, testCase.wantErr)
		}
	}
}

// TestDeriveKey checks that keys are deterministic, differ per purpose and per secret,
// and that an empty secret yields no key.
func TestDeriveKey(t *testing.T) {
	first := DeriveKey([]byte("secret"), "purpose a")
	if len(first) != 32 {
		t.Fatalf("key length = %d, want 32", len(first))
	}
	if !bytes.Equal(first, DeriveKey([]byte("secret"), "purpose a")) {
		t.Error("same input must give the same key")
	}
	if bytes.Equal(first, DeriveKey([]byte("secret"), "purpose b")) {
		t.Error("different purposes must give different keys")
	}
	if bytes.Equal(first, DeriveKey([]byte("other"), "purpose a")) {
		t.Error("different secrets must give different keys")
	}
	if DeriveKey(nil, "purpose a") != nil {
		t.Error("empty secret must give nil")
	}
}
