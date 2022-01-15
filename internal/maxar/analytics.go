package maxar

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

const (
	FunctionNDVI  = "ndvi"
	FunctionNDWI  = "ndwi"
	FunctionEVI   = "evi"
	FunctionNBR   = "nbr"
	FunctionPan   = "pansharp"
)

type AnalyticsFunction struct {
	Name        string
	Description string
	Bands       []string
}

var SupportedRasterFunctions = map[string]AnalyticsFunction{
	FunctionNDVI: {
		Name:        FunctionNDVI,
		Description: "Normalized Difference Vegetation Index. (NIR - R)/(NIR + R)",
		Bands:       []string{"nir", "red"},
	},
	FunctionNDWI: {
		Name:        FunctionNDWI,
		Description: "Normalized Difference Water Index. (G - NIR)/(G + NIR)",
		Bands:       []string{"green", "nir"},
	},
	FunctionEVI: {
		Name:        FunctionEVI,
		Description: "Enhanced Vegetation Index",
		Bands:       []string{"nir", "red", "blue"},
	},
	FunctionNBR: {
		Name:        FunctionNBR,
		Description: "Normalized Burn Ratio. (NIR - SWIR)/(NIR + SWIR)",
		Bands:       []string{"nir", "swir"},
	},
}

func (c *Client) RasterInfer(ctx context.Context, catalogID, function string, params map[string]string) (*RasterAnalyticsResponse, error) {
	if catalogID == "" {
		return nil, errors.New("maxar: catalog_id required")
	}
	if function == "" {
		return nil, errors.New("maxar: function required")
	}
	if _, ok := SupportedRasterFunctions[function]; !ok {
		return nil, fmt.Errorf("maxar: unsupported raster function %q", function)
	}

	path := fmt.Sprintf(APIPathAnalytics, function)
	body := RasterAnalyticsRequest{
		CatalogID:  catalogID,
		Function:   function,
		Parameters: params,
	}
	var out RasterAnalyticsResponse
	if _, err := c.Do(ctx, http.MethodPost, path, body, &out); err != nil {
		return nil, err
	}
	out.GeneratedAt = time.Now().UTC()
	return &out, nil
}

func (c *Client) NDVI(ctx context.Context, catalogID string) (*RasterAnalyticsResponse, error) {
	return c.RasterInfer(ctx, catalogID, FunctionNDVI, nil)
}

func (c *Client) NDWI(ctx context.Context, catalogID string) (*RasterAnalyticsResponse, error) {
	return c.RasterInfer(ctx, catalogID, FunctionNDWI, nil)
}

func (c *Client) ChangeMonitoring(ctx context.Context, q *ChangeMonitoringQuery) ([]ChangeAlert, error) {
	if q == nil {
		return nil, errors.New("maxar: change query required")
	}
	if q.AOI == nil || !q.AOI.Valid() {
		return nil, errors.New("maxar: valid AOI bbox required")
	}
	if q.StartDate.IsZero() || q.EndDate.IsZero() {
		return nil, errors.New("maxar: start_date and end_date required")
	}
	if q.StartDate.After(q.EndDate) {
		return nil, errors.New("maxar: start_date must be before end_date")
	}
	modality := q.Modality
	if modality == "" {
		modality = "EO"
	}

	disc := &DiscoveryRequest{
		Collections: []string{CollectionChangeMonitor},
		BBox:        q.AOI,
		DateTime:    fmt.Sprintf("%s/%s", q.StartDate.Format(time.RFC3339), q.EndDate.Format(time.RFC3339)),
		Limit:       50,
	}
	result, err := c.Search(ctx, disc)
	if err != nil {
		return nil, fmt.Errorf("change discovery: %w", err)
	}

	alerts := make([]ChangeAlert, 0, len(result.Features))
	for _, f := range result.Features {
		acq, _ := f.AcquisitionDate()
		changePct := 0.0
		if v, ok := f.Properties["change_percentage"]; ok {
			if fv, ok := v.(float64); ok {
				changePct = fv
			}
		}
		if q.MinChangePct > 0 && changePct < q.MinChangePct {
			continue
		}
		acquired, _ := time.Parse(time.RFC3339, acq)
		alerts = append(alerts, ChangeAlert{
			AlertID:      f.ID,
			CatalogIDOld: f.ID,
			CatalogIDNew: f.ID,
			AcquiredOld:  q.StartDate,
			AcquiredNew:  acquired,
			ChangePct:    changePct,
			GeometryWKT:  geometryToWKT(f.Geometry),
			Modality:     modality,
			Source:       "maxar_cm_" + modality,
		})
	}
	return alerts, nil
}

func geometryToWKT(geo map[string]interface{}) string {
	if geo == nil {
		return ""
	}
	t, _ := geo["type"].(string)
	if t == "Point" {
		c, _ := geo["coordinates"].([]interface{})
		if len(c) >= 2 {
			return fmt.Sprintf("POINT(%v %v)", c[0], c[1])
		}
	}
	if t == "Polygon" {
		coords, _ := geo["coordinates"].([]interface{})
		if len(coords) > 0 {
			ring, _ := coords[0].([]interface{})
			pts := ""
			for i, p := range ring {
				xy, _ := p.([]interface{})
				if len(xy) >= 2 {
					if i > 0 {
						pts += ","
					}
					pts += fmt.Sprintf("%v %v", xy[0], xy[1])
				}
			}
			if pts != "" {
				return fmt.Sprintf("POLYGON((%s))", pts)
			}
		}
	}
	return ""
}
