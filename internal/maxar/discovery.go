package maxar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

func (c *Client) Search(ctx context.Context, req *DiscoveryRequest) (*STACSearchResult, error) {
	if req == nil {
		return nil, errors.New("maxar: discovery request required")
	}
	if req.BBox == nil && len(req.Collections) == 0 && req.DateTime == "" {
		return nil, errors.New("maxar: at least one filter (bbox/collections/datetime) is required")
	}
	if req.BBox != nil && !req.BBox.Valid() {
		return nil, errors.New("maxar: invalid bbox")
	}

	collection := CollectionArchiveImagery
	if len(req.Collections) > 0 {
		collection = req.Collections[0]
	}

	path := fmt.Sprintf(APIPathDiscovery, collection)
	values := url.Values{}
	if req.BBox != nil {
		values.Set("bbox", fmt.Sprintf("%f,%f,%f,%f",
			req.BBox.MinLon, req.BBox.MinLat,
			req.BBox.MaxLon, req.BBox.MaxLat))
	}
	if req.DateTime != "" {
		values.Set("datetime", req.DateTime)
	}
	if req.Limit > 0 {
		values.Set("limit", strconv.Itoa(req.Limit))
	}
	if qs := values.Encode(); qs != "" {
		path += "?" + qs
	}

	var body interface{}
	if len(req.Query) > 0 {
		body = map[string]interface{}{"query": req.Query}
	}

	var out STACSearchResult
	resp, err := c.Do(ctx, http.MethodPost, path, body, &out)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusMethodNotAllowed {
			resp2, err2 := c.Do(ctx, http.MethodGet, path, nil, &out)
			if err2 != nil {
				return nil, err2
			}
			_ = resp2
			return &out, nil
		}
		return nil, err
	}
	return &out, nil
}

func (f *STACFeature) AcquisitionDate() (string, bool) {
	if f == nil {
		return "", false
	}
	if v, ok := f.Properties["datetime"]; ok {
		if s, ok := v.(string); ok {
			return s, true
		}
	}
	if v, ok := f.Properties["acquired"]; ok {
		if s, ok := v.(string); ok {
			return s, true
		}
	}
	return "", false
}

func (f *STACFeature) CatalogID() string {
	if f == nil {
		return ""
	}
	return f.ID
}

func (f *STACFeature) ResolutionM() (float64, bool) {
	if f == nil {
		return 0, false
	}
	if v, ok := f.Properties["gsd"]; ok {
		switch n := v.(type) {
		case float64:
			return n, true
		case json.Number:
			fv, err := n.Float64()
			if err == nil {
				return fv, true
			}
		}
	}
	return 0, false
}

func (f *STACFeature) AssetURL(rel string) string {
	if f == nil {
		return ""
	}
	for _, l := range f.Links {
		if l.Rel == rel {
			return l.Href
		}
	}
	if a, ok := f.Assets[rel]; ok {
		return a.Href
	}
	return ""
}
