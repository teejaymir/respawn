// The Keycloak client: setup, discovery and the common request to the Admin REST API, for which it uses a
// service account, with what its errors mean. What a refused value looks like is in refusals.go, logins are in
// client_login.go, accounts in client_users.go and groups in client_groups.go.

package keycloak

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"

	"respawn/internal/auth"
)

// Limits for every call to Keycloak.
const (
	requestTimeout       = 10 * time.Second // per call, also the timeout of the HTTP client
	maxResponseBytes     = 1 << 20          // 1 MiB: a misbehaving server must not fill the memory
	maxErrorExcerptChars = 200              // longest piece of a response body in error messages
)

// Client talks to one Keycloak realm. It is built once from the settings (Service.Client)
// and used from several requests at the same time.
type Client struct {
	log        *slog.Logger
	httpClient *http.Client

	verifier     *oidc.IDTokenVerifier
	clientID     string
	clientSecret string
	tokenURL     string
	tokenSource  oauth2.TokenSource // service account, renews its token itself
	adminBaseURL string             // .../admin/realms/<realm>
}

// Identity is what the verified ID token says about a user.
type Identity struct {
	Subject           string
	Email             string
	IsEmailVerified   bool
	PreferredUsername string
	GivenName         string
	FamilyName        string
	// HasProvenCode: this login sent a one-time code, and Keycloak says that it has checked it (amr, hasCodeMethod). That alone proves nothing: with
	// the reference values at the wrong steps of the flow Keycloak says so at every login. The account must have a code there as well (LoginMethods).
	HasProvenCode bool
}

// HasExactEmail is AdminUser.HasExactEmail for somebody who has just logged in.
func (identity Identity) HasExactEmail(email string) bool {
	return auth.IsSameEmail(identity.Email, email)
}

// issuerMismatchError says that the discovery document names another issuer than the
// settings (wrong URL entered or Keycloak's hostname is misconfigured). The test report
// shows both values.
type issuerMismatchError struct {
	Expected string
	Actual   string
}

// Error names both issuers.
func (err *issuerMismatchError) Error() string {
	return fmt.Sprintf("discovery names issuer %q, settings say %q", err.Actual, err.Expected)
}

// ---------- Construction and discovery ----------

// newClient builds the client from the settings: it fetches the discovery document,
// checks the issuer and prepares token endpoint, ID token verifier and service account.
// Any failure is ErrUnavailable (wrapping the cause).
func newClient(ctx context.Context, settings Settings, httpClient *http.Client) (*Client, error) {
	// 1. Discovery: via the internal URL if there is one, else the public one
	baseURL := settings.IssuerURL
	if settings.InternalURL != "" {
		baseURL = settings.InternalURL
	}
	providerConfig, err := fetchDiscovery(ctx, httpClient, baseURL)
	if err != nil {
		return nil, err
	}
	if providerConfig.IssuerURL != settings.IssuerURL {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable,
			&issuerMismatchError{Expected: settings.IssuerURL, Actual: providerConfig.IssuerURL})
	}

	// 2. Keycloak may advertise public addresses on the backchannel; the app can only
	//    reach the internal ones, so replace the issuer prefix of every endpoint
	if settings.InternalURL != "" {
		for _, endpoint := range []*string{&providerConfig.AuthURL, &providerConfig.TokenURL,
			&providerConfig.DeviceAuthURL, &providerConfig.UserInfoURL, &providerConfig.JWKSURL} {
			if rest, hasPrefix := strings.CutPrefix(*endpoint, settings.IssuerURL); hasPrefix {
				*endpoint = settings.InternalURL + rest
			}
		}
	}
	if providerConfig.TokenURL == "" || providerConfig.JWKSURL == "" {
		return nil, fmt.Errorf("%w: discovery document lacks token_endpoint or jwks_uri", ErrUnavailable)
	}

	// 3. Provider, verifier and service account. The context only carries the HTTP
	//    client and is detached from the request: the key set and the token source keep it.
	clientContext := oidc.ClientContext(context.WithoutCancel(ctx), httpClient)
	provider := providerConfig.NewProvider(clientContext)

	client := &Client{
		log:          slog.Default(),
		httpClient:   httpClient,
		verifier:     provider.Verifier(&oidc.Config{ClientID: settings.ClientID}),
		clientID:     settings.ClientID,
		clientSecret: settings.ClientSecret,
		tokenURL:     provider.Endpoint().TokenURL,
		adminBaseURL: adminBaseURL(baseURL),
	}
	client.tokenSource = client.tokenConfig().TokenSource(clientContext)
	return client, nil
}

// tokenConfig is the request for a token of the service account. Authenticate turns it into the login of a user.
func (c *Client) tokenConfig() *clientcredentials.Config {
	return &clientcredentials.Config{
		ClientID:     c.clientID,
		ClientSecret: c.clientSecret,
		TokenURL:     c.tokenURL,
		AuthStyle:    oauth2.AuthStyleInHeader, // no probing: one request per token
	}
}

// adminBaseURL derives the Admin REST API address from the realm URL: Keycloak serves
// the realm at <host>/realms/<name> and its administration at <host>/admin/realms/<name>.
func adminBaseURL(realmURL string) string {
	position := strings.LastIndex(realmURL, "/realms/")
	if position < 0 {
		return realmURL // unusual layout: the calls will fail visibly in the connection test
	}
	return realmURL[:position] + "/admin" + realmURL[position:]
}

// fetchDiscovery downloads and decodes <baseURL>/.well-known/openid-configuration.
func fetchDiscovery(ctx context.Context, httpClient *http.Client, baseURL string) (oidc.ProviderConfig, error) {
	var providerConfig oidc.ProviderConfig
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/.well-known/openid-configuration", nil)
	if err != nil {
		return providerConfig, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	response, err := httpClient.Do(request)
	if err != nil {
		return providerConfig, fmt.Errorf("%w: discovery: %w", ErrUnavailable, unwrapURLError(err))
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if err != nil {
		return providerConfig, fmt.Errorf("%w: discovery: %w", ErrUnavailable, err)
	}
	if response.StatusCode != http.StatusOK {
		return providerConfig, fmt.Errorf("%w: discovery answered %d: %s", ErrUnavailable,
			response.StatusCode, excerpt(body))
	}
	if err := json.Unmarshal(body, &providerConfig); err != nil {
		return providerConfig, fmt.Errorf("%w: discovery document: %w", ErrUnavailable, err)
	}
	return providerConfig, nil
}

// unwrapURLError removes the request URL from a transport error: the URL of an
// Admin API call may contain an e-mail address, which should not end up in logs.
func unwrapURLError(err error) error {
	var urlError *url.Error
	if errors.As(err, &urlError) {
		return urlError.Err
	}
	return err
}

// excerpt shortens a response body for error messages.
func excerpt(body []byte) string {
	text := strings.Join(strings.Fields(string(body)), " ")
	if runes := []rune(text); len(runes) > maxErrorExcerptChars {
		return string(runes[:maxErrorExcerptChars]) + "…"
	}
	return text
}

// ---------- Admin REST API ----------

// adminResponse is the answer of an Admin API call.
type adminResponse struct {
	Status int
	Header http.Header
	Body   []byte
}

// isSuccess reports a 2xx status.
func (response *adminResponse) isSuccess() bool {
	return response.Status >= 200 && response.Status < 300
}

// isKeycloakAnswer reports whether an error answer comes from Keycloak itself: it names the reason in the JSON field
// "error". The page of a proxy in front of it does not.
func (response *adminResponse) isKeycloakAnswer() bool {
	var body struct {
		Error string `json:"error"`
	}
	return json.Unmarshal(response.Body, &body) == nil && body.Error != ""
}

// errorFor maps a non-2xx answer to an error: 401/403 means the service account lacks
// roles, anything else is ErrUnavailable with status and a short excerpt of the body. A 404 that may mean "gone" goes
// through confirmNotFound or confirmMissing instead.
func (response *adminResponse) errorFor() error {
	if response.Status == http.StatusUnauthorized || response.Status == http.StatusForbidden {
		return ErrForbidden
	}
	return fmt.Errorf("%w: admin API answered %d: %s", ErrUnavailable, response.Status, excerpt(response.Body))
}

// callAdmin sends one request to the Admin API with the service account's token.
// requestBody (if not nil) is sent as JSON; path segments are already escaped by the caller.
func (c *Client) callAdmin(ctx context.Context, method, apiPath string, query url.Values, requestBody any) (*adminResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	var bodyReader io.Reader
	if requestBody != nil {
		encoded, err := json.Marshal(requestBody)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(encoded)
	}
	address := c.adminBaseURL + apiPath
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, method, address, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if requestBody != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Accept", "application/json")

	// The token comes from the service account's source; it is renewed when it expires
	token, err := c.tokenSource.Token()
	if err != nil {
		return nil, fmt.Errorf("%w: service account token: %w", ErrUnavailable, unwrapURLError(err))
	}
	token.SetAuthHeader(request)

	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("%w: %s admin API: %w", ErrUnavailable, method, unwrapURLError(err))
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: reading admin API answer: %w", ErrUnavailable, err)
	}
	return &adminResponse{Status: response.StatusCode, Header: response.Header, Body: responseBody}, nil
}

// confirmNotFound says what response, a 404 on reading something, means. A proxy in front of Keycloak that lost its
// route and an unknown realm answer 404 as well, and callers delete accounts and forget groups on "not found". So it
// is ErrNotFound only if the answer comes from Keycloak itself (a proxy may fail for this one request) and the realm
// still answers the user count, otherwise ErrUnavailable.
func (c *Client) confirmNotFound(ctx context.Context, response *adminResponse) error {
	if !response.isKeycloakAnswer() {
		return response.errorFor()
	}
	if _, err := c.CountUsers(ctx); err != nil {
		return fmt.Errorf("%w: admin API answered 404 and the realm does not answer: %w", ErrUnavailable, err)
	}
	return ErrNotFound
}

// confirmMissing says what a 404 on a change means: ErrNotFound only if one of the objects the change needs (paths
// of users or groups) is really gone. If all are still there, something in between refused the change (a proxy that
// lets only reading through), and that is ErrUnavailable.
func (c *Client) confirmMissing(ctx context.Context, refused *adminResponse, neededPaths ...string) error {
	for _, neededPath := range neededPaths {
		response, err := c.callAdmin(ctx, http.MethodGet, neededPath, nil, nil)
		if err != nil {
			return err
		}
		if response.Status == http.StatusNotFound {
			return c.confirmNotFound(ctx, response)
		}
		if !response.isSuccess() {
			return response.errorFor()
		}
	}
	return refused.errorFor()
}

// CheckServiceAccount fetches a token for the service account (client credentials) and
// reports whether Keycloak hands one out – the second step of the connection test.
func (c *Client) CheckServiceAccount() error {
	if _, err := c.tokenSource.Token(); err != nil {
		return fmt.Errorf("%w: service account token: %w", ErrUnavailable, unwrapURLError(err))
	}
	return nil
}

// CountUsers returns the number of users in the realm (GET /users/count).
func (c *Client) CountUsers(ctx context.Context) (int, error) {
	response, err := c.callAdmin(ctx, http.MethodGet, "/users/count", nil, nil)
	if err != nil {
		return 0, err
	}
	if !response.isSuccess() {
		return 0, response.errorFor()
	}
	count, err := strconv.Atoi(strings.TrimSpace(string(response.Body)))
	if err != nil {
		return 0, fmt.Errorf("%w: user count is not a number", ErrUnavailable)
	}
	return count, nil
}
