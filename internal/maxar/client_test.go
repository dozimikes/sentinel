package maxar

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewClient_APIKeyAuth(t *testing.T) {
	c, err := NewClient(WithAPIKeyAuth("test-key-abc"), WithBaseURL("https://example.local"))
	require.NoError(t, err)
	require.NotNil(t, c)
	assert.Equal(t, AuthModeAPIKey, c.authMode)
	assert.Equal(t, "test-key-abc", c.apiKey)
	assert.Equal(t, "https://example.local", c.BaseURL())
}

func TestNewClient_BearerAuth(t *testing.T) {
	c, err := NewClient(WithBearerAuth("user", "pass"))
	require.NoError(t, err)
	require.NotNil(t, c)
	assert.Equal(t, AuthModeBearer, c.authMode)
	assert.Equal(t, "user", c.username)
	assert.Equal(t, "pass", c.password)
}

func TestNewClient_Validation(t *testing.T) {
	_, err := NewClient()
	assert.Error(t, err, "no auth mode should error")

	_, err = NewClient(WithBearerAuth("", "pass"))
	assert.Error(t, err, "empty username should error")

	_, err = NewClient(WithBearerAuth("user", ""))
	assert.Error(t, err, "empty password should error")

	_, err = NewClient(WithAPIKeyAuth(""))
	assert.Error(t, err, "empty api key should error")
}

func TestBBox_Valid(t *testing.T) {
	cases := []struct {
		name  string
		bbox  BBox
		valid bool
	}{
		{"valid Abuja", BBox{MinLon: 7.0, MinLat: 8.5, MaxLon: 7.8, MaxLat: 9.5}, true},
		{"invalid lon order", BBox{MinLon: 7.8, MinLat: 8.5, MaxLon: 7.0, MaxLat: 9.5}, false},
		{"invalid lat order", BBox{MinLon: 7.0, MinLat: 9.5, MaxLon: 7.8, MaxLat: 8.5}, false},
		{"lon out of range", BBox{MinLon: -181, MinLat: 0, MaxLon: 180, MaxLat: 1}, false},
		{"lat out of range", BBox{MinLon: 0, MinLat: -91, MaxLon: 1, MaxLat: 1}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.valid, tc.bbox.Valid())
		})
	}
}

func TestURLEscape(t *testing.T) {
	assert.Equal(t, "hello", urlEscape("hello"))
	assert.Equal(t, "hello%20world", urlEscape("hello world"))
	assert.Equal(t, "a%26b%3Dc", urlEscape("a&b=c"))
	assert.Equal(t, "%C3%A9", urlEscape("é"))
}

func TestEnsureAuth_BearerRefresh(t *testing.T) {
	issued := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/token" {
			issued++
			resp := TokenResponse{
				AccessToken: "token-" + string(rune('0'+issued)),
				TokenType:   "bearer",
				ExpiresIn:   3600,
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}
		auth := r.Header.Get("Authorization")
		if auth != "Bearer token-1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]string{"ok": "yes"})
	}))
	defer srv.Close()

	c, err := NewClient(
		WithBearerAuth("u", "p"),
		WithBaseURL(srv.URL),
		WithTokenURL(srv.URL+"/auth/token"),
	)
	require.NoError(t, err)

	ctx := context.Background()
	var out map[string]string
	_, err = c.Do(ctx, http.MethodGet, "/resource", nil, &out)
	require.NoError(t, err)
	assert.Equal(t, "yes", out["ok"])
	assert.Equal(t, 1, issued)

	c.Do(ctx, http.MethodGet, "/resource", nil, &out)
	assert.Equal(t, 1, issued, "token should be cached")
}

func TestAPIKeyAuth_HeaderInjection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("maxar-api-key") != "my-secret-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c, err := NewClient(WithAPIKeyAuth("my-secret-key"), WithBaseURL(srv.URL))
	require.NoError(t, err)

	resp, err := c.Do(context.Background(), http.MethodGet, "/test", nil, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestCreateAPIKey_RequiresBearer(t *testing.T) {
	c, err := NewClient(WithAPIKeyAuth("k"))
	require.NoError(t, err)
	_, err = c.CreateAPIKey(context.Background(), &CreateAPIKeyRequest{Name: "x"})
	assert.Error(t, err, "api key auth cannot create keys")
	assert.Contains(t, err.Error(), "bearer auth")
}

func TestCreateAPIKey_NameRequired(t *testing.T) {
	c, err := NewClient(WithBearerAuth("u", "p"))
	require.NoError(t, err)
	_, err = c.CreateAPIKey(context.Background(), &CreateAPIKeyRequest{})
	assert.Error(t, err, "name required")
}

func TestRasterFunctions_Supported(t *testing.T) {
	_, ok := SupportedRasterFunctions[FunctionNDVI]
	assert.True(t, ok, "NDVI should be registered")
	_, ok = SupportedRasterFunctions[FunctionNDWI]
	assert.True(t, ok, "NDWI should be registered")
	_, ok = SupportedRasterFunctions["bogus"]
	assert.False(t, ok)
}

func TestSTACFeature_Accessors(t *testing.T) {
	f := &STACFeature{
		ID:   "cat-1234",
		BBox: []float64{7.0, 8.5, 7.8, 9.5},
		Properties: map[string]interface{}{
			"datetime": "2026-01-15T10:30:00Z",
			"gsd":      0.30,
		},
		Links: []STACLink{
			{Rel: "self", Href: "https://example/item/cat-1234"},
			{Rel: "order", Href: "https://example/order/cat-1234"},
		},
	}
	assert.Equal(t, "cat-1234", f.CatalogID())
	dt, ok := f.AcquisitionDate()
	assert.True(t, ok)
	assert.Equal(t, "2026-01-15T10:30:00Z", dt)
	res, ok := f.ResolutionM()
	assert.True(t, ok)
	assert.InDelta(t, 0.30, res, 0.001)
	assert.Equal(t, "https://example/item/cat-1234", f.AssetURL("self"))
	assert.Equal(t, "https://example/order/cat-1234", f.AssetURL("order"))
}

func TestIsConfigured(t *testing.T) {
	orig := map[string]string{
		EnvMaxarUsername: "",
		EnvMaxarPassword: "",
		EnvMaxarAPIKey:   "",
	}
	for k := range orig {
		orig[k] = getenvClear(k)
	}
	t.Cleanup(func() {
		for k, v := range orig {
			t.Setenv(k, v)
		}
	})

	t.Setenv(EnvMaxarAPIKey, "")
	t.Setenv(EnvMaxarUsername, "")
	t.Setenv(EnvMaxarPassword, "")
	assert.False(t, IsConfigured(), "nothing set")

	t.Setenv(EnvMaxarAPIKey, "abc")
	assert.True(t, IsConfigured(), "api key set")

	t.Setenv(EnvMaxarAPIKey, "")
	t.Setenv(EnvMaxarUsername, "u")
	t.Setenv(EnvMaxarPassword, "p")
	assert.True(t, IsConfigured(), "bearer creds set")

	t.Setenv(EnvMaxarPassword, "   ")
	assert.False(t, IsConfigured(), "whitespace password treated as empty")
}

func TestGeometryToWKT(t *testing.T) {
	poly := map[string]interface{}{
		"type": "Polygon",
		"coordinates": []interface{}{
			[]interface{}{
				[]interface{}{7.0, 8.5},
				[]interface{}{7.5, 8.5},
				[]interface{}{7.5, 9.0},
				[]interface{}{7.0, 9.0},
				[]interface{}{7.0, 8.5},
			},
		},
	}
	wkt := geometryToWKT(poly)
	assert.Contains(t, wkt, "POLYGON")
	assert.Contains(t, wkt, "7 8.5")

	pt := map[string]interface{}{
		"type":        "Point",
		"coordinates": []interface{}{7.3985, 9.0765},
	}
	wkt = geometryToWKT(pt)
	assert.Equal(t, "POINT(7.3985 9.0765)", wkt)

	assert.Equal(t, "", geometryToWKT(nil))
}

func TestChangeMonitoring_Validation(t *testing.T) {
	c, err := NewClient(WithAPIKeyAuth("k"))
	require.NoError(t, err)
	ctx := context.Background()

	_, err = c.ChangeMonitoring(ctx, nil)
	assert.Error(t, err)

	start := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC)
	badBBox := &BBox{MinLon: 10, MinLat: 0, MaxLon: 1, MaxLat: 1}
	q := &ChangeMonitoringQuery{AOI: badBBox, StartDate: start, EndDate: end}
	_, err = c.ChangeMonitoring(ctx, q)
	assert.Error(t, err, "invalid bbox should error")

	q.AOI = &BBox{MinLon: 1, MinLat: 0, MaxLon: 10, MaxLat: 1}
	q.StartDate = end
	q.EndDate = start
	_, err = c.ChangeMonitoring(ctx, q)
	assert.Error(t, err, "start after end should error")
}

func getenvClear(k string) string {
	v := os.Getenv(k)
	os.Unsetenv(k)
	return v
}

func TestNewClientFromEnv_APIKey(t *testing.T) {
	keys := []string{EnvMaxarAPIKey, EnvMaxarUsername, EnvMaxarPassword, EnvMaxarBaseURL, EnvMaxarTokenURL}
	orig := make(map[string]string, len(keys))
	for _, k := range keys {
		orig[k] = getenvClear(k)
	}
	t.Cleanup(func() {
		for k, v := range orig {
			if v == "" {
				os.Unsetenv(k)
			} else {
				t.Setenv(k, v)
			}
		}
	})

	t.Setenv(EnvMaxarAPIKey, "env-key-123")
	t.Setenv(EnvMaxarBaseURL, "https://env.maxar.local")
	c, err := NewClientFromEnv()
	require.NoError(t, err)
	require.NotNil(t, c)
	assert.Equal(t, AuthModeAPIKey, c.authMode)
	assert.Equal(t, "env-key-123", c.apiKey)
	assert.Equal(t, "https://env.maxar.local", c.BaseURL())
}

func TestNewClientFromEnv_Bearer(t *testing.T) {
	keys := []string{EnvMaxarAPIKey, EnvMaxarUsername, EnvMaxarPassword, EnvMaxarBaseURL, EnvMaxarTokenURL}
	orig := make(map[string]string, len(keys))
	for _, k := range keys {
		orig[k] = getenvClear(k)
	}
	t.Cleanup(func() {
		for k, v := range orig {
			if v == "" {
				os.Unsetenv(k)
			} else {
				t.Setenv(k, v)
			}
		}
	})

	t.Setenv(EnvMaxarUsername, "env-user")
	t.Setenv(EnvMaxarPassword, "env-pass")
	c, err := NewClientFromEnv()
	require.NoError(t, err)
	require.NotNil(t, c)
	assert.Equal(t, AuthModeBearer, c.authMode)
	assert.Equal(t, "env-user", c.username)
	assert.Equal(t, "env-pass", c.password)
	assert.Equal(t, DefaultBaseURL, c.BaseURL())
}

func TestNewClientFromEnv_NoAuth(t *testing.T) {
	keys := []string{EnvMaxarAPIKey, EnvMaxarUsername, EnvMaxarPassword}
	orig := make(map[string]string, len(keys))
	for _, k := range keys {
		orig[k] = getenvClear(k)
	}
	t.Cleanup(func() {
		for k, v := range orig {
			if v == "" {
				os.Unsetenv(k)
			} else {
				t.Setenv(k, v)
			}
		}
	})

	_, err := NewClientFromEnv()
	assert.Error(t, err, "no auth in env should error")
}

func TestStatusCapabilities(t *testing.T) {
	assert.Contains(t, SupportedRasterFunctions, FunctionNDVI)
	assert.Contains(t, SupportedRasterFunctions, FunctionNDWI)
	assert.Contains(t, SupportedRasterFunctions, FunctionEVI)
	assert.Contains(t, SupportedRasterFunctions, FunctionNBR)

	_, ok := SupportedRasterFunctions[FunctionNDVI]
	assert.True(t, ok)
	assert.Equal(t, FunctionNDVI, SupportedRasterFunctions[FunctionNDVI].Name)
	assert.NotEmpty(t, SupportedRasterFunctions[FunctionNDVI].Description)
	assert.NotEmpty(t, SupportedRasterFunctions[FunctionNDVI].Bands)

	assert.Equal(t, "vivid", CollectionVividBasemap)
	assert.Equal(t, "archive", CollectionArchiveImagery)
	assert.Equal(t, "changemonitor", CollectionChangeMonitor)

	assert.Equal(t, "FastView", TaskingTierFastView)
	assert.Equal(t, "FlexView", TaskingTierFlexView)

	c, err := NewClient(WithAPIKeyAuth("k"), WithBaseURL("http://x"))
	require.NoError(t, err)
	assert.Equal(t, "api-key", c.AuthModeLabel())

	c2, err := NewClient(WithBearerAuth("u", "p"))
	require.NoError(t, err)
	assert.Equal(t, "bearer", c2.AuthModeLabel())
}

func TestNormalizeSurface(t *testing.T) {
	cases := []struct {
		input    string
		expected string
	}{
		{"imagery", SurfaceImagery},
		{"image", SurfaceImagery},
		{"eo", SurfaceImagery},
		{"  IMAGERY  ", SurfaceImagery},
		{"basemap", SurfaceBasemap},
		{"vivid", SurfaceBasemap},
		{"3d", Surface3D},
		{"terrain", Surface3D},
		{"", SurfaceBasemap},
		{"custom", "custom"},
	}
	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			assert.Equal(t, tc.expected, normalizeSurface(tc.input))
		})
	}
}

func TestDefaultLayerForSurface(t *testing.T) {
	assert.Equal(t, LayerArchiveImagery, defaultLayerForSurface(SurfaceImagery))
	assert.Equal(t, LayerVividBasemap, defaultLayerForSurface(SurfaceBasemap))
	assert.Equal(t, "Terrain3D", defaultLayerForSurface(Surface3D))
	assert.Equal(t, LayerVividBasemap, defaultLayerForSurface("unknown"))
}

func TestParseRetryAfter(t *testing.T) {
	assert.Equal(t, time.Duration(0), parseRetryAfter(""))
	assert.Equal(t, 30*time.Second, parseRetryAfter("30"))
	assert.Equal(t, 0*time.Second, parseRetryAfter("abc"))
}

func TestBuildDefaultOrderPipelines(t *testing.T) {
	pipes := BuildDefaultOrderPipelines(nil, true, "", "")
	assert.Len(t, pipes, 1)
	assert.Equal(t, PipelineDeliverToDownload, pipes[0].Name)

	bbox := &BBox{MinLon: 1, MinLat: 2, MaxLon: 3, MaxLat: 4}
	pipes = BuildDefaultOrderPipelines(bbox, true, "", "")
	assert.Len(t, pipes, 2)
	assert.Equal(t, PipelineImageChipping, pipes[0].Name)
	assert.Equal(t, PipelineDeliverToDownload, pipes[1].Name)

	pipes = BuildDefaultOrderPipelines(nil, false, "mybucket", "prefix/")
	assert.Len(t, pipes, 1)
	assert.Equal(t, PipelineDeliverToS3, pipes[0].Name)
	assert.Equal(t, "mybucket", pipes[0].Parameters["bucket"])
	assert.Equal(t, "prefix/", pipes[0].Parameters["prefix"])
}
