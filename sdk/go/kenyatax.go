// Package kenyataxsdk provides a typed Go HTTP client for the Kenya Tax Compliance API.
package kenyataxsdk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/internal/httpguard"
)

// Client talks to a running Kenya Tax Compliance HTTP server.
type Client struct {
	BaseURL    string
	AuthToken  string
	HTTPClient *http.Client
	// UseJSONNumber preserves exact integers in response maps.
	UseJSONNumber bool
}

// NewClient validates baseURL and constructs an SDK Client.
func NewClient(baseURL, authToken string) (*Client, error) {
	u, err := httpguard.Endpoint(baseURL, true)
	if err != nil {
		return nil, fmt.Errorf("invalid base URL: %w", err)
	}
	if u.ForceQuery || u.RawQuery != "" {
		return nil, errors.New("base URL cannot contain a query")
	}
	return &Client{
		BaseURL:    strings.TrimRight(u.String(), "/"),
		AuthToken:  authToken,
		HTTPClient: httpguard.Client(15*time.Second, nil),
	}, nil
}

func (c *Client) Calculate(ctx context.Context, payload map[string]any) (map[string]any, error) {
	return c.doJSON(ctx, http.MethodPost, "/v1/tax/calculate", payload)
}

// CalculateStatutory sends a statutory tax calculation request.
func (c *Client) CalculateStatutory(ctx context.Context, payload map[string]any) (map[string]any, error) {
	return c.doJSON(ctx, http.MethodPost, "/v1/tax/statutory", payload)
}

func (c *Client) Suggest(ctx context.Context, query string) (map[string]any, error) {
	if strings.TrimSpace(query) == "" {
		return nil, errors.New("query is required")
	}
	return c.doJSON(ctx, http.MethodGet, "/v1/tax/suggest?q="+url.QueryEscape(query), nil)
}

func (c *Client) CreateInvoice(ctx context.Context, payload map[string]any) (map[string]any, error) {
	return c.doJSON(ctx, http.MethodPost, "/v1/invoices", payload)
}

func (c *Client) doJSON(ctx context.Context, method, path string, body any) (map[string]any, error) {
	if c == nil {
		return nil, errors.New("kenyatax SDK client is not initialized (use NewClient)")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	baseURL := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if baseURL == "" {
		return nil, errors.New("SDK client base URL is required (use NewClient)")
	}
	if body == nil && (method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch) {
		return nil, errors.New("request payload is required")
	}
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, baseURL+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.AuthToken != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(c.AuthToken))
	}
	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = httpguard.Client(15*time.Second, nil)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := httpguard.ReadBody(resp.Body, 2<<20)
	if err != nil {
		return nil, err
	}
	if !json.Valid(raw) {
		return nil, fmt.Errorf("HTTP %d: invalid JSON response", resp.StatusCode)
	}
	var out map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	if c.UseJSONNumber {
		dec.UseNumber()
	}
	if err := dec.Decode(&out); err != nil || out == nil {
		return nil, fmt.Errorf("HTTP %d: expected a JSON object", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return out, &ResponseError{StatusCode: resp.StatusCode, Message: fmt.Sprint(out["error"])}
	}
	return out, nil
}

// ResponseError describes an API error response. The original response map
// remains available to the caller and can contain a durable fiscal result.
type ResponseError struct {
	StatusCode int
	Message    string
}

func (e *ResponseError) Error() string {
	return fmt.Sprintf("HTTP %d: %s", e.StatusCode, e.Message)
}
