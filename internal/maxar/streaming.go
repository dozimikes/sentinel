package maxar

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// GetTile fetches a single OGC tile (PNG/JPEG/WebP) from the Maxar Streaming API.
// Returns the raw bytes and content-type for direct proxying to the browser.
func (c *Client) GetTile(ctx context.Context, surface, layer string, z, x, y int, format string) ([]byte, string, error) {
	if c == nil {
		return nil, "", ErrClientNotConfigured
	}
	surface = normalizeSurface(surface)
	if layer == "" {
		layer = defaultLayerForSurface(surface)
	}
	if format == "" {
		format = "image/png"
	}
	apiPath := fmt.Sprintf(APIPathStreamTile, surface, layer, z, x, y)
	reqURL := c.baseURL + apiPath
	qs := url.Values{}
	qs.Set("format", format)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL+"?"+qs.Encode(), nil)
	if err != nil {
		return nil, "", fmt.Errorf("tile request build failed: %w", err)
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, "", fmt.Errorf("tile fetch: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return nil, "", fmt.Errorf("tile %s/%s z=%d %d,%d: status %d body=%s", surface, layer, z, x, y, resp.StatusCode, truncateBytes(body, 512))
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = format
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, ct, fmt.Errorf("tile read: %w", err)
	}
	return body, ct, nil
}

// GetWMTSCapabilitiesXML returns the raw GetCapabilities XML for the given
// WMTS surface. The XML is passed through unmodified so the caller can parse
// with OGC-compatible clients (OpenLayers, Leaflet, Cesium).
func (c *Client) GetWMTSCapabilitiesXML(ctx context.Context, surface string) (string, error) {
	if c == nil {
		return "", ErrClientNotConfigured
	}
	surface = normalizeSurface(surface)
	apiPath := fmt.Sprintf(APIPathStreamWMTS, surface)
	reqURL := c.baseURL + apiPath
	qs := url.Values{}
	qs.Set("service", "WMTS")
	qs.Set("request", "GetCapabilities")
	qs.Set("version", WMTSVersion)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL+"?"+qs.Encode(), nil)
	if err != nil {
		return "", fmt.Errorf("wmts cap req: %w", err)
	}
	resp, err := c.do(req)
	if err != nil {
		return "", fmt.Errorf("wmts cap fetch: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("wmts %s caps: status %d body=%s", surface, resp.StatusCode, truncateBytes(body, 512))
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("wmts cap read: %w", err)
	}
	return string(raw), nil
}

// GetWMSImage proxies a WMS GetMap request to Maxar's Streaming WMS v1 endpoint.
// width/height are in pixels; bboxCrs is typically "EPSG:4326".
// Returns the rendered image bytes + content-type.
func (c *Client) GetWMSImage(ctx context.Context, surface, layers, bboxCrs string, bbox BBox, w, h int, style string) ([]byte, string, error) {
	if c == nil {
		return nil, "", ErrClientNotConfigured
	}
	surface = normalizeSurface(surface)
	if layers == "" {
		layers = defaultLayerForSurface(surface)
	}
	if bboxCrs == "" {
		bboxCrs = "EPSG:4326"
	}
	if w <= 0 || h <= 0 {
		return nil, "", fmt.Errorf("width/height required")
	}
	apiPath := fmt.Sprintf(APIPathStreamWMS, surface)
	reqURL := c.baseURL + apiPath
	qs := url.Values{}
	qs.Set("service", "WMS")
	qs.Set("request", "GetMap")
	qs.Set("version", WMSVersion)
	qs.Set("layers", layers)
	if style != "" {
		qs.Set("styles", style)
	}
	qs.Set("crs", bboxCrs)
	qs.Set("bbox", fmt.Sprintf("%f,%f,%f,%f", bbox.MinLon, bbox.MinLat, bbox.MaxLon, bbox.MaxLat))
	qs.Set("width", strconv.Itoa(w))
	qs.Set("height", strconv.Itoa(h))
	qs.Set("format", "image/png")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL+"?"+qs.Encode(), nil)
	if err != nil {
		return nil, "", fmt.Errorf("wms req build: %w", err)
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, "", fmt.Errorf("wms fetch: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return nil, "", fmt.Errorf("wms getmap status %d: %s", resp.StatusCode, truncateBytes(body, 512))
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "image/png"
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, ct, fmt.Errorf("wms read: %w", err)
	}
	return body, ct, nil
}

// Get3DSTileset returns the root tileset.json for Cesium-compatible 3D Surface
// Models. Callers embed this URL in Cesium's Cesium3DTileset.fromUrl().
func (c *Client) Get3DSTileset(ctx context.Context) (*TerrainTileset3D, error) {
	if c == nil {
		return nil, ErrClientNotConfigured
	}
	var ts TerrainTileset3D
	if err := c.getJSON(ctx, APIPath3DSM, &ts); err != nil {
		return nil, fmt.Errorf("3dsm tileset: %w", err)
	}
	return &ts, nil
}

// Get3DSTileBytes fetches a single 3D terrain tile (b3dm/quantized-mesh) by path.
func (c *Client) Get3DSTileBytes(ctx context.Context, relativePath string) ([]byte, string, error) {
	if c == nil {
		return nil, "", ErrClientNotConfigured
	}
	p := strings.TrimPrefix(relativePath, "/")
	apiPath := "/streaming/3d/terrain/v1/" + p
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+apiPath, nil)
	if err != nil {
		return nil, "", fmt.Errorf("3d tile req: %w", err)
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, "", fmt.Errorf("3d tile fetch: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return nil, "", fmt.Errorf("3d tile %s status %d: %s", relativePath, resp.StatusCode, truncateBytes(body, 256))
	}
	ct := resp.Header.Get("Content-Type")
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, ct, fmt.Errorf("3d tile read: %w", err)
	}
	return body, ct, nil
}

// TileURLForLeaflet builds a templated tile URL string suitable for Leaflet's
// L.tileLayer(urlTemplate). It embeds {z}/{x}/{y} tokens and the client's
// api_key auth query param (or tells client to inject bearer header instead).
func (c *Client) TileURLForLeaflet(surface, layer, format string) string {
	surface = normalizeSurface(surface)
	if layer == "" {
		layer = defaultLayerForSurface(surface)
	}
	if format == "" {
		format = "image/png"
	}
	tmpl := c.baseURL + fmt.Sprintf(APIPathStreamTile, surface, layer) + "/{z}/{x}/{y}" +
		"?format=" + url.QueryEscape(format)
	if c.authMode == AuthModeAPIKey {
		return tmpl + "&maxar_api_key=" + url.QueryEscape(c.apiKey)
	}
	return tmpl
}

func normalizeSurface(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "imagery", "image", "eo":
		return SurfaceImagery
	case "basemap", "vivid":
		return SurfaceBasemap
	case "3d", "3dsm", "terrain", "mesh":
		return Surface3D
	default:
		if s == "" {
			return SurfaceBasemap
		}
		return strings.ToLower(s)
	}
}

func defaultLayerForSurface(surface string) string {
	switch surface {
	case SurfaceImagery:
		return LayerArchiveImagery
	case SurfaceBasemap:
		return LayerVividBasemap
	case Surface3D:
		return "Terrain3D"
	default:
		return LayerVividBasemap
	}
}
