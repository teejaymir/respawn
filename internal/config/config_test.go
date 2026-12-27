package config

import "testing"

// TestPrefixesFromEnvironment checks prefixes, single addresses, spaces and errors.
func TestPrefixesFromEnvironment(t *testing.T) {
	t.Setenv("TEST_PROXIES", " 10.89.0.0/16 , 127.0.0.1,::1 ,")
	prefixes, err := prefixesFromEnvironment("TEST_PROXIES")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"10.89.0.0/16", "127.0.0.1/32", "::1/128"}
	if len(prefixes) != len(want) {
		t.Fatalf("got %v, want %v", prefixes, want)
	}
	for i := range want {
		if prefixes[i].String() != want[i] {
			t.Errorf("entry %d = %s, want %s", i, prefixes[i], want[i])
		}
	}

	t.Setenv("TEST_PROXIES", "")
	if prefixes, err = prefixesFromEnvironment("TEST_PROXIES"); err != nil || len(prefixes) != 0 {
		t.Errorf("empty: got %v, %v", prefixes, err)
	}

	t.Setenv("TEST_PROXIES", "10.0.0.1, nonsense")
	if _, err = prefixesFromEnvironment("TEST_PROXIES"); err == nil {
		t.Error("invalid entry must be an error")
	}
}

// TestSecretKeyFromEnvironment checks a valid key, an empty value and the two kinds of invalid values.
func TestSecretKeyFromEnvironment(t *testing.T) {
	validKey := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	t.Setenv("TEST_SECRET_KEY", validKey)
	secretKey, err := secretKeyFromEnvironment("TEST_SECRET_KEY")
	if err != nil || len(secretKey) != 32 {
		t.Fatalf("valid key: got %d bytes, %v", len(secretKey), err)
	}

	t.Setenv("TEST_SECRET_KEY", "")
	if secretKey, err = secretKeyFromEnvironment("TEST_SECRET_KEY"); err != nil || secretKey != nil {
		t.Errorf("empty: got %v, %v", secretKey, err)
	}

	t.Setenv("TEST_SECRET_KEY", "0123456789abcdef")
	if _, err = secretKeyFromEnvironment("TEST_SECRET_KEY"); err == nil {
		t.Error("wrong length must be an error")
	}

	t.Setenv("TEST_SECRET_KEY", "zz"+validKey[2:])
	if _, err = secretKeyFromEnvironment("TEST_SECRET_KEY"); err == nil {
		t.Error("non-hex characters must be an error")
	}
}

// TestLoadEnvironment checks that APP_ENV accepts only production and development and
// defaults to production.
func TestLoadEnvironment(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://localhost/respawn")
	tests := []struct {
		value      string
		want       string
		wantsError bool
	}{
		{value: "", want: "production"},
		{value: "production", want: "production"},
		{value: "development", want: "development"},
		{value: "dev", wantsError: true},
		{value: "Production", wantsError: true},
	}
	for _, test := range tests {
		t.Setenv("APP_ENV", test.value)
		loadedConfig, err := Load()
		if test.wantsError {
			if err == nil {
				t.Errorf("APP_ENV=%q: want an error", test.value)
			}
			continue
		}
		if err != nil || loadedConfig.Environment != test.want {
			t.Errorf("APP_ENV=%q: got %q, %v, want %q", test.value, loadedConfig.Environment, err, test.want)
		}
	}
}
