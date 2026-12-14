// Package push delivers notifications to Android devices through Firebase
// Cloud Messaging (HTTP v1).
//
// The server mints its own OAuth2 access token from the stored service-account
// JSON, so the only third-party dependency is FCM itself. No retries are
// attempted: callers decide when a failure is worth another attempt, and
// Result.Permanent distinguishes "this registration is gone" from an ordinary,
// usually transient, error.
package push

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// fcmScope is the only OAuth2 scope FCM HTTP v1 needs.
	fcmScope = "https://www.googleapis.com/auth/firebase.messaging"
	// defaultTokenURI is where a Google service account exchanges its signed
	// JWT for an access token.
	defaultTokenURI   = "https://oauth2.googleapis.com/token"
	fcmEndpointFormat = "https://fcm.googleapis.com/v1/projects/%s/messages:send"
	sendTimeout       = 30 * time.Second
	// defaultNotificationChannelID matches the Android manifest and the
	// NotificationChannel created by MainActivity.
	defaultNotificationChannelID = "heat_race_updates"
)

// Notification is a single push message rendered for Android.
type Notification struct {
	Title string
	Body  string
	// Data carries extra keys the app can read; it is sent alongside the
	// notification block.
	Data map[string]string
}

// Result reports the outcome of a delivery attempt to one device.
type Result struct {
	Target    string // FCM registration token
	Err       error
	Permanent bool // true => caller must deactivate the registration
}

// OK reports whether the delivery succeeded.
func (r Result) OK() bool { return r.Err == nil }

// serviceAccount is the subset of the Google service-account JSON the sender
// needs. Extra keys are ignored.
type serviceAccount struct {
	ProjectID   string `json:"project_id"`
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
	TokenURI    string `json:"token_uri"`
}

// Sender sends notifications through Firebase Cloud Messaging HTTP v1 using a
// service-account JSON document. It caches the OAuth2 access token for its own
// lifetime, so one Sender should be reused for a whole fan-out.
type Sender struct {
	projectID string
	email     string
	key       *rsa.PrivateKey
	tokenURI  string
	client    *http.Client
	endpoint  string

	access    string
	expiresAt time.Time
}

// NewSender parses the service-account JSON and validates the key material. A
// malformed document fails here, not at the first send. httpClient may be nil.
// When projectID is supplied and non-empty it overrides the project_id from
// the service account JSON, so the admin-configured Firebase project is used.
func NewSender(serviceAccountJSON string, httpClient *http.Client, projectID ...string) (*Sender, error) {
	raw := strings.TrimSpace(serviceAccountJSON)
	if raw == "" {
		return nil, errors.New("push: service account JSON is required")
	}
	var account serviceAccount
	if err := json.Unmarshal([]byte(raw), &account); err != nil {
		return nil, fmt.Errorf("push: parse service account: %w", err)
	}
	if strings.TrimSpace(account.ProjectID) == "" {
		return nil, errors.New("push: service account has no project_id")
	}
	if strings.TrimSpace(account.ClientEmail) == "" {
		return nil, errors.New("push: service account has no client_email")
	}

	key, err := parsePrivateKey(account.PrivateKey)
	if err != nil {
		return nil, err
	}

	tokenURI := strings.TrimSpace(account.TokenURI)
	if tokenURI == "" {
		tokenURI = defaultTokenURI
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: sendTimeout}
	}

	effectiveProjectID := strings.TrimSpace(account.ProjectID)
	if len(projectID) > 0 {
		if configured := strings.TrimSpace(projectID[0]); configured != "" {
			effectiveProjectID = configured
		}
	}

	return &Sender{
		projectID: effectiveProjectID,
		email:     account.ClientEmail,
		key:       key,
		tokenURI:  tokenURI,
		client:    httpClient,
		endpoint:  fmt.Sprintf(fcmEndpointFormat, effectiveProjectID),
	}, nil
}

// ProjectID is the Firebase project the sender delivers to.
func (s *Sender) ProjectID() string { return s.projectID }

// parsePrivateKey accepts the PKCS#8 PEM encoding Google issues, and the
// legacy PKCS#1 form, so an operator pasting either is not punished.
func parsePrivateKey(pemKey string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(strings.TrimSpace(pemKey)))
	if block == nil {
		return nil, errors.New("push: service account private key is not valid PEM")
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		rsaKey, ok := key.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("push: service account private key is not an RSA key")
		}
		return rsaKey, nil
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("push: parse service account private key: %w", err)
	}
	return key, nil
}

type fcmNotification struct {
	Title string `json:"title,omitempty"`
	Body  string `json:"body,omitempty"`
}

type fcmAndroidNotification struct {
	ChannelID string `json:"channel_id,omitempty"`
}

type fcmAndroid struct {
	Priority     string                  `json:"priority,omitempty"`
	Notification *fcmAndroidNotification `json:"notification,omitempty"`
}

type fcmMessage struct {
	Token        string            `json:"token"`
	Notification *fcmNotification  `json:"notification,omitempty"`
	Data         map[string]string `json:"data,omitempty"`
	Android      *fcmAndroid       `json:"android,omitempty"`
}

type fcmRequest struct {
	Message fcmMessage `json:"message"`
}

// Send delivers n to each token, sequentially, and returns one Result per token
// in input order. It never retries.
func (s *Sender) Send(ctx context.Context, tokens []string, n Notification) []Result {
	results := make([]Result, 0, len(tokens))
	if len(tokens) == 0 {
		return results
	}
	access, err := s.accessToken(ctx)
	if err != nil {
		for _, token := range tokens {
			results = append(results, Result{Target: token, Err: err})
		}
		return results
	}
	for _, token := range tokens {
		results = append(results, s.sendOne(ctx, token, access, n))
	}
	return results
}

func (s *Sender) sendOne(ctx context.Context, token, access string, n Notification) Result {
	res := Result{Target: token}
	if token == "" {
		res.Err = errors.New("push: empty FCM token")
		return res
	}

	body, err := json.Marshal(fcmRequest{Message: fcmMessage{
		Token: token,
		Notification: &fcmNotification{
			Title: n.Title,
			Body:  n.Body,
		},
		Data: n.Data,
		Android: &fcmAndroid{
			Priority:     "high",
			Notification: &fcmAndroidNotification{ChannelID: defaultNotificationChannelID},
		},
	}})
	if err != nil {
		res.Err = errors.New("push: marshal FCM request: " + err.Error())
		return res
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(body))
	if err != nil {
		res.Err = errors.New("push: build FCM request: " + err.Error())
		return res
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+access)

	resp, err := s.client.Do(req)
	if err != nil {
		res.Err = sanitizeErr(fmt.Errorf("push: FCM request failed: %w", err), token)
		return res
	}
	defer func() { _ = resp.Body.Close() }()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return res
	}
	permanent, msg := classifyFCM(resp.StatusCode, raw)
	res.Err = fmt.Errorf("push: FCM returned %d: %s", resp.StatusCode, sanitizeErr(errors.New(msg), token))
	res.Permanent = permanent
	return res
}

// accessToken returns a cached OAuth2 access token, minting one when it is
// missing or about to expire.
func (s *Sender) accessToken(ctx context.Context) (string, error) {
	if s.access != "" && time.Now().Before(s.expiresAt) {
		return s.access, nil
	}

	assertion, err := s.signedAssertion()
	if err != nil {
		return "", err
	}

	form := url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"assertion":  {assertion},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.tokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", errors.New("push: build token request: " + err.Error())
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := s.client.Do(req)
	if err != nil {
		return "", errors.New("push: token request failed")
	}
	defer func() { _ = resp.Body.Close() }()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("push: token endpoint returned %d", resp.StatusCode)
	}

	var token struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &token); err != nil || token.AccessToken == "" {
		return "", errors.New("push: token endpoint returned no access token")
	}

	lifetime := time.Duration(token.ExpiresIn) * time.Second
	if lifetime <= 0 {
		lifetime = time.Hour
	}
	// Refresh a minute early so a token cannot expire mid-request.
	s.expiresAt = time.Now().Add(lifetime - time.Minute)
	s.access = token.AccessToken
	return s.access, nil
}

// signedAssertion builds the RS256 JWT Google accepts for the service account.
func (s *Sender) signedAssertion() (string, error) {
	now := time.Now()
	header, err := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	if err != nil {
		return "", fmt.Errorf("push: marshal JWT header: %w", err)
	}
	claims, err := json.Marshal(map[string]any{
		"iss":   s.email,
		"scope": fcmScope,
		"aud":   s.tokenURI,
		"iat":   now.Unix(),
		"exp":   now.Add(time.Hour).Unix(),
	})
	if err != nil {
		return "", fmt.Errorf("push: marshal JWT claims: %w", err)
	}

	signingInput := base64.RawURLEncoding.EncodeToString(header) + "." +
		base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signingInput))
	signature, err := rsa.SignPKCS1v15(rand.Reader, s.key, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("push: sign JWT: %w", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

type fcmErrorEnvelope struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error"`
}

// classifyFCM maps an FCM response to (permanent, readable message).
func classifyFCM(status int, body []byte) (permanent bool, message string) {
	message = http.StatusText(status)
	if message == "" {
		message = "unexpected response"
	}

	var env fcmErrorEnvelope
	if err := json.Unmarshal(body, &env); err == nil && env.Error.Message != "" {
		message = env.Error.Message
	}

	if status < 200 || status >= 300 {
		switch {
		case status == http.StatusNotFound:
			return true, message
		case env.Error.Status == "NOT_FOUND" || env.Error.Status == "UNREGISTERED":
			return true, message
		case env.Error.Status == "INVALID_ARGUMENT" &&
			strings.Contains(strings.ToLower(message), "registration token"):
			return true, message
		}
	}
	return false, message
}

func sanitizeErr(err error, token string) error {
	if token == "" || err == nil {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), token, "[token]"))
}
