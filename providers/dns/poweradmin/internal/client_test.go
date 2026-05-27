package internal

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/go-acme/lego/v5/internal/tester/servermock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mockBuilder() *servermock.Builder[*Client] {
	return servermock.NewBuilder[*Client](
		func(server *httptest.Server) (*Client, error) {
			serverURL, _ := url.Parse(server.URL)

			client := NewClient(serverURL, "secret", "", "")
			client.HTTPClient = server.Client()

			return client, nil
		},
		servermock.CheckHeader().WithJSONHeaders().With(APIKeyHeader, "secret"))
}

func TestClient_joinPath(t *testing.T) {
	testCases := []struct {
		desc     string
		baseURL  string
		uri      []string
		expected string
	}{
		{
			desc:     "host without path",
			baseURL:  "https://example.com",
			uri:      []string{"zones"},
			expected: "https://example.com/api/v2/zones",
		},
		{
			desc:     "host with path",
			baseURL:  "https://example.com/pa",
			uri:      []string{"zones", "1", "records"},
			expected: "https://example.com/pa/api/v2/zones/1/records",
		},
		{
			desc:     "trailing slash",
			baseURL:  "https://example.com/pa/",
			uri:      []string{"zones"},
			expected: "https://example.com/pa/api/v2/zones",
		},
	}

	for _, test := range testCases {
		t.Run(test.desc, func(t *testing.T) {
			t.Parallel()

			host, err := url.Parse(test.baseURL)
			require.NoError(t, err)

			client := NewClient(host, "secret", "", "")
			endpoint := client.joinPath(test.uri...)

			assert.Equal(t, test.expected, endpoint.String())
		})
	}
}

func TestClient_FindZoneByName(t *testing.T) {
	client := mockBuilder().
		Route("GET /api/v2/zones",
			servermock.ResponseFromFixture("zones.json")).
		Build(t)

	zone, err := client.FindZoneByName(t.Context(), "example.org")
	require.NoError(t, err)

	assert.Equal(t, &Zone{
		ID:        1,
		Name:      "example.org",
		Type:      "master",
		CreatedAt: "2023-01-01T12:00:00Z",
		UpdatedAt: "2023-01-01T12:00:00Z",
	}, zone)
}

func TestClient_FindZoneByName_notFound(t *testing.T) {
	client := mockBuilder().
		Route("GET /api/v2/zones",
			servermock.ResponseFromFixture("zones.json")).
		Build(t)

	_, err := client.FindZoneByName(t.Context(), "missing.test")
	require.Error(t, err)
}

func TestClient_ListRecords(t *testing.T) {
	client := mockBuilder().
		Route("GET /api/v2/zones/1/records",
			servermock.ResponseFromFixture("records.json")).
		Build(t)

	records, err := client.ListRecords(t.Context(), 1)
	require.NoError(t, err)

	require.Len(t, records, 2)
	assert.Equal(t, 11, records[1].ID)
	assert.Equal(t, "TXT", records[1].Type)
	assert.Equal(t, "_acme-challenge.example.org", records[1].Name)
}

func TestClient_CreateRecord(t *testing.T) {
	client := mockBuilder().
		Route("POST /api/v2/zones/1/records",
			servermock.ResponseFromFixture("record-create.json"),
			servermock.CheckRequestJSONBodyFromFixture("record-create-request.json")).
		Build(t)

	record := Record{
		Name:    "_acme-challenge.example.org",
		Type:    "TXT",
		Content: "challenge-value",
		TTL:     120,
	}

	created, err := client.CreateRecord(t.Context(), 1, record)
	require.NoError(t, err)

	assert.Equal(t, 42, created.ID)
	assert.Equal(t, "challenge-value", created.Content)
}

func TestClient_CreateRecord_error(t *testing.T) {
	client := mockBuilder().
		Route("POST /api/v2/zones/1/records",
			servermock.ResponseFromFixture("error.json").
				WithStatusCode(http.StatusUnprocessableEntity)).
		Build(t)

	_, err := client.CreateRecord(t.Context(), 1, Record{Type: "INVALID"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "VALIDATION_ERROR")
}

func TestClient_DeleteRecord(t *testing.T) {
	client := mockBuilder().
		Route("DELETE /api/v2/zones/1/records/42", nil).
		Build(t)

	err := client.DeleteRecord(t.Context(), 1, 42)
	require.NoError(t, err)
}

func TestClient_UpdateRecord(t *testing.T) {
	client := mockBuilder().
		Route("PUT /api/v2/zones/1/records/42",
			servermock.ResponseFromFixture("record-create.json"),
			servermock.CheckRequestJSONBodyFromFixture("record-create-request.json")).
		Build(t)

	record := Record{
		Name:    "_acme-challenge.example.org",
		Type:    "TXT",
		Content: "challenge-value",
		TTL:     120,
	}

	err := client.UpdateRecord(t.Context(), 1, 42, record)
	require.NoError(t, err)
}

func TestClient_BasicAuth(t *testing.T) {
	builder := servermock.NewBuilder[*Client](
		func(server *httptest.Server) (*Client, error) {
			serverURL, _ := url.Parse(server.URL)
			client := NewClient(serverURL, "", "admin", "pw")
			client.HTTPClient = server.Client()
			return client, nil
		},
		servermock.CheckHeader().WithJSONHeaders().
			With("Authorization", "Basic YWRtaW46cHc="))

	client := builder.
		Route("GET /api/v2/zones",
			servermock.ResponseFromFixture("zones.json")).
		Build(t)

	_, err := client.FindZoneByName(t.Context(), "example.org")
	require.NoError(t, err)
}
