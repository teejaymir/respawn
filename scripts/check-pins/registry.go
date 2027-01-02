package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
)

// maxAnswerBytes limits what is read of an answer; the list of an image has a few kilobytes.
const maxAnswerBytes = 4 << 20

// indexTypes are the two spellings of the list an image has for its architectures. Its digest is the one that belongs into the
// Dockerfile: with the digest of a single architecture nobody could build on another one.
var indexTypes = []string{"application/vnd.oci.image.index.v1+json", "application/vnd.docker.distribution.manifest.list.v2+json"}

// challengeField matches a field of the header WWW-Authenticate, e.g. realm="https://auth.docker.io/token".
var challengeField = regexp.MustCompile(`(\w+)="([^"]*)"`)

// newRegistryClient returns a client that stays on https, also after a redirect.
func newRegistryClient() *http.Client {
	return &http.Client{CheckRedirect: func(request *http.Request, _ []*http.Request) error {
		if request.URL.Scheme != "https" {
			return errors.New("redirect away from https")
		}
		return nil
	}}
}

// lookUpDigest returns the digest of the image the tag stands for now. It is calculated from the list itself, not taken from a
// header.
func lookUpDigest(ctx context.Context, client *http.Client, image imageReference) (string, error) {
	host := image.Registry
	if host == "docker.io" {
		host = "registry-1.docker.io" // the name in images is not the address of the registry
	}
	address := "https://" + host + "/v2/" + image.Repository + "/manifests/" + image.Tag

	response, body, err := get(ctx, client, address, "")
	if err != nil {
		return "", err
	}
	// Registries want a token also from somebody without an account, and say in the first answer where to get it.
	if response.StatusCode == http.StatusUnauthorized {
		token, err := fetchToken(ctx, client, response.Header.Get("WWW-Authenticate"))
		if err != nil {
			return "", err
		}
		if response, body, err = get(ctx, client, address, token); err != nil {
			return "", err
		}
	}
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s answered %s", host, response.Status)
	}
	if contentType := response.Header.Get("Content-Type"); !slices.Contains(indexTypes, contentType) {
		return "", fmt.Errorf("%s answered with %q instead of the list of architectures", host, contentType)
	}
	sum := sha256.Sum256(body)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// fetchToken gets the token for reading that the registry asks for in its header WWW-Authenticate.
func fetchToken(ctx context.Context, client *http.Client, challenge string) (string, error) {
	fields := map[string]string{}
	for _, match := range challengeField.FindAllStringSubmatch(challenge, -1) {
		fields[match[1]] = match[2]
	}
	address, err := url.Parse(fields["realm"])
	if err != nil || address.Scheme != "https" {
		return "", fmt.Errorf("the registry names no https address for its token: %q", challenge)
	}
	address.RawQuery = url.Values{"service": {fields["service"]}, "scope": {fields["scope"]}}.Encode()
	response, body, err := get(ctx, client, address.String(), "")
	if err != nil {
		return "", err
	}
	var answer struct {
		Token string `json:"token"`
	}
	if response.StatusCode != http.StatusOK || json.Unmarshal(body, &answer) != nil || answer.Token == "" {
		return "", fmt.Errorf("got no token from %s: %s", address.Host, response.Status)
	}
	return answer.Token, nil
}

// get loads an address, with the token if there is one. A longer answer than maxAnswerBytes is an error: its digest would be wrong.
func get(ctx context.Context, client *http.Client, address, token string) (*http.Response, []byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, nil, err
	}
	for _, indexType := range indexTypes {
		request.Header.Add("Accept", indexType)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxAnswerBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if len(body) > maxAnswerBytes {
		return nil, nil, fmt.Errorf("the answer of %s is too long", request.URL.Host)
	}
	return response, body, nil
}
