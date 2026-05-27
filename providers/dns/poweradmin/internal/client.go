package internal

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/go-acme/lego/v5/internal/errutils"
)

// APIKeyHeader is the header name used to authenticate with the Poweradmin v2 API.
const APIKeyHeader = "X-API-Key"

// defaultPageLimit is the page size used when iterating over paginated endpoints.
const defaultPageLimit = 100

// Client is the Poweradmin v2 API client.
type Client struct {
	apiKey   string
	username string
	password string

	Host       *url.URL
	HTTPClient *http.Client
}

// NewClient creates a new Poweradmin API Client.
// Either apiKey or username/password must be provided.
func NewClient(host *url.URL, apiKey, username, password string) *Client {
	return &Client{
		apiKey:     apiKey,
		username:   username,
		password:   password,
		Host:       host,
		HTTPClient: &http.Client{Timeout: 30 * time.Second},
	}
}

// FindZoneByName lists zones and returns the one whose name matches `name`.
// Poweradmin v2 does not currently expose a get-zone-by-name endpoint, so we paginate.
func (c *Client) FindZoneByName(ctx context.Context, name string) (*Zone, error) {
	page := 1
	for {
		zones, pagination, err := c.listZonesPage(ctx, page, defaultPageLimit)
		if err != nil {
			return nil, err
		}

		for i := range zones {
			if strings.EqualFold(zones[i].Name, name) {
				return &zones[i], nil
			}
		}

		if pagination == nil || page >= pagination.Pages || len(zones) == 0 {
			break
		}
		page++
	}

	return nil, fmt.Errorf("zone %q not found", name)
}

func (c *Client) listZonesPage(ctx context.Context, page, limit int) ([]Zone, *Pagination, error) {
	endpoint := c.joinPath("zones")

	q := endpoint.Query()
	q.Set("page", strconv.Itoa(page))
	q.Set("limit", strconv.Itoa(limit))
	endpoint.RawQuery = q.Encode()

	req, err := newJSONRequest(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, nil, err
	}

	raw, err := c.do(req)
	if err != nil {
		return nil, nil, err
	}

	var resp APIResponse[[]Zone]
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, nil, fmt.Errorf("unmarshal zones: %w", err)
	}

	return resp.Data, resp.Pagination, nil
}

// ListRecords returns all records for a zone.
func (c *Client) ListRecords(ctx context.Context, zoneID int) ([]Record, error) {
	var all []Record

	page := 1
	for {
		endpoint := c.joinPath("zones", strconv.Itoa(zoneID), "records")

		q := endpoint.Query()
		q.Set("page", strconv.Itoa(page))
		q.Set("limit", strconv.Itoa(defaultPageLimit))
		endpoint.RawQuery = q.Encode()

		req, err := newJSONRequest(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}

		raw, err := c.do(req)
		if err != nil {
			return nil, err
		}

		var resp APIResponse[[]Record]
		if err := json.Unmarshal(raw, &resp); err != nil {
			return nil, fmt.Errorf("unmarshal records: %w", err)
		}

		all = append(all, resp.Data...)

		if resp.Pagination == nil || page >= resp.Pagination.Pages || len(resp.Data) == 0 {
			break
		}
		page++
	}

	return all, nil
}

// CreateRecord creates a single record in the given zone.
func (c *Client) CreateRecord(ctx context.Context, zoneID int, record Record) (*Record, error) {
	endpoint := c.joinPath("zones", strconv.Itoa(zoneID), "records")

	req, err := newJSONRequest(ctx, http.MethodPost, endpoint, record)
	if err != nil {
		return nil, err
	}

	raw, err := c.do(req)
	if err != nil {
		return nil, err
	}

	var resp APIResponse[Record]
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("unmarshal record: %w", err)
	}

	return &resp.Data, nil
}

// UpdateRecord replaces a record in place.
func (c *Client) UpdateRecord(ctx context.Context, zoneID, recordID int, record Record) error {
	endpoint := c.joinPath("zones", strconv.Itoa(zoneID), "records", strconv.Itoa(recordID))

	req, err := newJSONRequest(ctx, http.MethodPut, endpoint, record)
	if err != nil {
		return err
	}

	_, err = c.do(req)
	return err
}

// DeleteRecord removes a record from a zone.
func (c *Client) DeleteRecord(ctx context.Context, zoneID, recordID int) error {
	endpoint := c.joinPath("zones", strconv.Itoa(zoneID), "records", strconv.Itoa(recordID))

	req, err := newJSONRequest(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return err
	}

	_, err = c.do(req)
	return err
}

func (c *Client) joinPath(elem ...string) *url.URL {
	p := path.Join(elem...)

	if !strings.HasPrefix(p, "/api/v2") {
		p = path.Join("/api/v2", p)
	}

	return c.Host.JoinPath(p)
}

func (c *Client) do(req *http.Request) (json.RawMessage, error) {
	if c.apiKey != "" {
		req.Header.Set(APIKeyHeader, c.apiKey)
	} else if c.username != "" {
		req.SetBasicAuth(c.username, c.password)
	}

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, errutils.NewHTTPDoError(req, err)
	}

	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response body: %w", err)
	}

	// Try to decode the envelope, even on non-2xx responses, so we can surface
	// the API's structured error message when present.
	var envelope struct {
		Success bool            `json:"success"`
		Error   *APIError       `json:"error,omitempty"`
		Data    json.RawMessage `json:"data,omitempty"`
	}

	if len(body) > 0 {
		if jsonErr := json.Unmarshal(body, &envelope); jsonErr != nil {
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				return nil, errutils.NewUnexpectedResponseStatusCodeError(req, resp)
			}
			return nil, errutils.NewUnmarshalError(req, resp.StatusCode, body, jsonErr)
		}
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if envelope.Error != nil {
			return nil, fmt.Errorf("error talking to Poweradmin API (status %d): %w", resp.StatusCode, envelope.Error)
		}
		return nil, errutils.NewUnexpectedResponseStatusCodeError(req, resp)
	}

	if !envelope.Success && envelope.Error != nil {
		return nil, fmt.Errorf("error talking to Poweradmin API: %w", envelope.Error)
	}

	// Return the full body so callers can decode `data` into the right type.
	return body, nil
}

func newJSONRequest(ctx context.Context, method string, endpoint *url.URL, payload any) (*http.Request, error) {
	buf := new(bytes.Buffer)

	if payload != nil {
		if err := json.NewEncoder(buf).Encode(payload); err != nil {
			return nil, fmt.Errorf("failed to create request JSON body: %w", err)
		}
	}

	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(endpoint.String(), "/"), buf)
	if err != nil {
		return nil, fmt.Errorf("unable to create request: %w", err)
	}

	req.Header.Set("Accept", "application/json")

	if method != http.MethodGet && method != http.MethodDelete {
		req.Header.Set("Content-Type", "application/json")
	}

	return req, nil
}
