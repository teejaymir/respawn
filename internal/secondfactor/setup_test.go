package secondfactor

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"rsc.io/qr"

	"respawn/internal/auth"
	"respawn/internal/secrets"
	"respawn/internal/totp"
)

// newTestService creates a service that only sets up apps: without a database and without mail.
func newTestService(t *testing.T, key byte) *Service {
	t.Helper()
	box, err := secrets.New(bytes.Repeat([]byte{key}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return NewService(nil, box, nil, func() string { return "Respawn" }, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// TestSetupToken checks that only the token of the same account counts, for half an hour. What else is no token is up to secrets.FormSeal.
func TestSetupToken(t *testing.T) {
	service := newTestService(t, 1)
	started := time.Unix(1_800_000_000, 0)
	service.now = func() time.Time { return started }
	owner := auth.User{ID: 7}
	setup, err := service.Begin(owner)
	if err != nil {
		t.Fatal(err)
	}
	otherPurpose, err := secrets.NewFormSeal(service.box, "something else", time.Hour).Seal(started, setupToken{UserID: 7, Secret: totp.NewSecret()})
	if err != nil {
		t.Fatal(err)
	}
	foreignKey, err := newTestService(t, 2).Begin(owner)
	if err != nil {
		t.Fatal(err)
	}

	for _, testCase := range []struct {
		name    string
		userID  int64
		token   string
		elapsed time.Duration
		want    error
	}{
		{"valid", 7, setup.Token, 0, nil},
		{"valid until the last second", 7, setup.Token, setupLifetime - time.Second, nil},
		{"expired", 7, setup.Token, setupLifetime, ErrInvalidSetup},
		{"another account", 8, setup.Token, 0, ErrInvalidSetup},
		{"another key", 7, foreignKey.Token, 0, ErrInvalidSetup},
		{"another purpose", 7, otherPurpose, 0, ErrInvalidSetup},
		{"empty", 7, "", 0, ErrInvalidSetup},
	} {
		service.now = func() time.Time { return started.Add(testCase.elapsed) }
		resumed, err := service.Resume(auth.User{ID: testCase.userID}, testCase.token)
		if !errors.Is(err, testCase.want) || (err == nil) != (resumed != nil) {
			t.Errorf("%s: Resume = %v, %v, want %v", testCase.name, resumed != nil, err, testCase.want)
		}
		if err == nil && (resumed.Key() != setup.Key() || resumed.QRCode() != setup.QRCode()) {
			t.Errorf("%s: Resume shows another secret", testCase.name)
		}
	}
}

// TestVerifySetup checks the first code of a new app, and that an app without a code proves nothing.
func TestVerifySetup(t *testing.T) {
	service := newTestService(t, 1)
	moment := time.Unix(1_800_000_000, 0)
	service.now = func() time.Time { return moment }
	owner := auth.User{ID: 7}
	setup, err := service.Begin(owner)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := service.openToken(owner.ID, setup.Token)
	if err != nil {
		t.Fatal(err)
	}
	if want := totp.EncodeSecret(secret); strings.ReplaceAll(setup.Key(), "-", "") != want {
		t.Errorf("Key() = %q, want %q in groups", setup.Key(), want)
	}
	step := totp.StepAt(moment)
	code := totp.CodeAt(secret, step)
	proven, err := service.VerifySetup(owner, setup.Token, code[:3]+" "+code[3:])
	if err != nil || proven.step != step || !bytes.Equal(proven.secret, secret) {
		t.Errorf("right code: step %d, %v, want %d", proven.step, err, step)
	}
	for name, typed := range map[string]string{"empty": "", "older": totp.CodeAt(secret, step-2), "eight digits": code + "00"} {
		if _, err := service.VerifySetup(owner, setup.Token, typed); !errors.Is(err, ErrWrongCode) {
			t.Errorf("%s: %v, want ErrWrongCode", name, err)
		}
	}
	if _, err := service.VerifySetup(auth.User{ID: 8}, setup.Token, code); !errors.Is(err, ErrInvalidSetup) {
		t.Errorf("another account: %v, want ErrInvalidSetup", err)
	}
}

// TestSetupHidesSecret checks that a setup in a log line or a dump does not name the secret.
func TestSetupHidesSecret(t *testing.T) {
	setup, err := newTestService(t, 1).Begin(auth.User{ID: 7})
	if err != nil {
		t.Fatal(err)
	}
	text := fmt.Sprintf("%v %+v %#v", *setup, *setup, *setup)
	if strings.Contains(text, setup.Key()) || strings.Contains(text, setup.QRCode().Path) {
		t.Errorf("a printed setup contains the secret: %s", text)
	}
}

// TestBeginWithoutKey checks that nothing can be set up without APP_SECRET_KEY.
func TestBeginWithoutKey(t *testing.T) {
	service := NewService(nil, nil, nil, func() string { return "Respawn" }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if setup, err := service.Begin(auth.User{ID: 7}); setup != nil || !errors.Is(err, ErrNotAvailable) {
		t.Errorf("Begin = %v, %v, want ErrNotAvailable", setup, err)
	}
	if _, err := service.Resume(auth.User{ID: 7}, "token"); !errors.Is(err, ErrInvalidSetup) {
		t.Errorf("Resume = %v, want ErrInvalidSetup", err)
	}
}

// TestQRCode draws the path back into modules and compares them with those of the encoder.
func TestQRCode(t *testing.T) {
	const text = "otpauth://totp/Respawn:a%40example.org?secret=GEZDGNBVGY3TQOJQ&issuer=Respawn"
	code, err := newQRCode(text)
	if err != nil {
		t.Fatal(err)
	}
	want, err := qr.Encode(text, qr.L)
	if err != nil {
		t.Fatal(err)
	}
	if code.Size != want.Size+8 {
		t.Fatalf("Size = %d, want %d", code.Size, want.Size+8)
	}
	black := map[[2]int]bool{}
	rectangle := regexp.MustCompile(`M(\d+) (\d+)h(\d+)v1h-(\d+)z`)
	if rest := rectangle.ReplaceAllString(code.Path, ""); rest != "" {
		t.Fatalf("unexpected path commands: %q", rest)
	}
	for _, match := range rectangle.FindAllStringSubmatch(code.Path, -1) {
		numbers := make([]int, 4)
		for i := range numbers {
			numbers[i], _ = strconv.Atoi(match[i+1])
		}
		if numbers[2] != numbers[3] {
			t.Fatalf("open rectangle %q", match[0])
		}
		for x := numbers[0]; x < numbers[0]+numbers[2]; x++ {
			black[[2]int{x, numbers[1]}] = true
		}
	}
	for y := range code.Size {
		for x := range code.Size {
			if black[[2]int{x, y}] != want.Black(x-4, y-4) {
				t.Fatalf("module %d,%d: black = %t", x, y, black[[2]int{x, y}])
			}
		}
	}
}

// TestQRCodeLongestSetup checks that the longest title and address fit: 60 characters of four bytes (site.NormalizeSiteTitle) and 254 bytes.
func TestQRCodeLongestSetup(t *testing.T) {
	uri := totp.SetupURI(strings.Repeat("🎮", 60), strings.Repeat("ü", 127), totp.NewSecret())
	if _, err := newQRCode(uri); err != nil {
		t.Errorf("%d characters: %v", len(uri), err)
	}
}
