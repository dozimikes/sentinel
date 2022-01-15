package maxar

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// ListOrders returns paginated orders with optional filters.
// Status filter: pending/accepted/in_progress/delivered/failed/cancelled
// Date filters: ISO-8601 strings (YYYY-MM-DD or RFC3339)
func (c *Client) ListOrders(ctx context.Context, status string, sinceDate, untilDate string, limit, offset int) ([]Order, int64, error) {
	if c == nil {
		return nil, 0, ErrClientNotConfigured
	}
	qs := url.Values{}
	if status != "" {
		qs.Set("status", status)
	}
	if sinceDate != "" {
		qs.Set("since", sinceDate)
	}
	if untilDate != "" {
		qs.Set("until", untilDate)
	}
	if limit > 0 {
		qs.Set("limit", fmt.Sprintf("%d", limit))
	}
	if offset > 0 {
		qs.Set("offset", fmt.Sprintf("%d", offset))
	}
	u := APIPathOrdering
	if len(qs) > 0 {
		u += "?" + qs.Encode()
	}
	var out struct {
		Items  []Order `json:"items"`
		Total  int64   `json:"total"`
	}
	if err := c.getJSON(ctx, u, &out); err != nil {
		return nil, 0, fmt.Errorf("list orders: %w", err)
	}
	return out.Items, out.Total, nil
}

// GetOrder fetches a single order by ID.
func (c *Client) GetOrder(ctx context.Context, orderID string) (*Order, error) {
	if c == nil {
		return nil, ErrClientNotConfigured
	}
	if orderID == "" {
		return nil, fmt.Errorf("order id required")
	}
	var o Order
	if err := c.getJSON(ctx, fmt.Sprintf(APIPathOrderingWithID, orderID), &o); err != nil {
		return nil, fmt.Errorf("get order %s: %w", orderID, err)
	}
	return &o, nil
}

// CreateOrder submits a new order. Pipelines must include at least one
// delivery pipeline (S3 or download).
func (c *Client) CreateOrder(ctx context.Context, req *CreateOrderRequest) (*Order, error) {
	if c == nil {
		return nil, ErrClientNotConfigured
	}
	if req == nil {
		return nil, fmt.Errorf("request required")
	}
	if req.Name == "" {
		return nil, fmt.Errorf("order name required")
	}
	if len(req.CatalogIDs) == 0 {
		return nil, fmt.Errorf("at least one catalog_id required")
	}
	if len(req.Pipelines) == 0 {
		return nil, fmt.Errorf("at least one pipeline required")
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshall order req: %w", err)
	}
	httpReq, err := c.newAuthRequest(ctx, http.MethodPost, c.baseURL+APIPathOrdering, body)
	if err != nil {
		return nil, fmt.Errorf("build order req: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := c.do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("create order: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, readHTTPError(resp, "create order")
	}
	var o Order
	if err := json.NewDecoder(resp.Body).Decode(&o); err != nil {
		return nil, fmt.Errorf("decode order resp: %w", err)
	}
	return &o, nil
}

// CancelOrder cancels an order if still cancellable (pending/accepted only).
func (c *Client) CancelOrder(ctx context.Context, orderID string) (*Order, error) {
	if c == nil {
		return nil, ErrClientNotConfigured
	}
	if orderID == "" {
		return nil, fmt.Errorf("order id required")
	}
	httpReq, err := c.newAuthRequest(ctx, http.MethodDelete, c.baseURL+fmt.Sprintf(APIPathOrderingWithID, orderID), nil)
	if err != nil {
		return nil, fmt.Errorf("build cancel req: %w", err)
	}
	resp, err := c.do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("cancel order: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, readHTTPError(resp, "cancel order "+orderID)
	}
	var o Order
	if err := json.NewDecoder(resp.Body).Decode(&o); err != nil {
		return nil, fmt.Errorf("decode cancel resp: %w", err)
	}
	return &o, nil
}

// DeliverNow forces immediate delivery re-attempt on a failed order.
func (c *Client) DeliverNow(ctx context.Context, orderID string) (*Order, error) {
	if c == nil {
		return nil, ErrClientNotConfigured
	}
	if orderID == "" {
		return nil, fmt.Errorf("order id required")
	}
	httpReq, err := c.newAuthRequest(ctx, http.MethodPost,
		c.baseURL+fmt.Sprintf(APIPathOrderingWithID, orderID)+"/deliver", []byte(`{}`))
	if err != nil {
		return nil, fmt.Errorf("build deliver req: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := c.do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("deliver order: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, readHTTPError(resp, "deliver order "+orderID)
	}
	var o Order
	if err := json.NewDecoder(resp.Body).Decode(&o); err != nil {
		return nil, fmt.Errorf("decode deliver resp: %w", err)
	}
	return &o, nil
}

// BuildDefaultOrderPipelines returns a common two-step pipeline: image chipping
// by bbox (optional) + deliver to download URL.
func BuildDefaultOrderPipelines(bbox *BBox, download bool, s3bucket, s3prefix string) []CreatePipelineRequest {
	pipes := []CreatePipelineRequest{}
	if bbox != nil && bbox.Valid() {
		pipes = append(pipes, CreatePipelineRequest{
			Name: PipelineImageChipping,
			Parameters: map[string]interface{}{
				"bbox": []float64{bbox.MinLon, bbox.MinLat, bbox.MaxLon, bbox.MaxLat},
				"crs":  "EPSG:4326",
			},
		})
	}
	if download {
		pipes = append(pipes, CreatePipelineRequest{
			Name: PipelineDeliverToDownload,
			Parameters: map[string]interface{}{
				"expiry_hours": 168,
			},
		})
	}
	if s3bucket != "" {
		p := map[string]interface{}{
			"bucket": s3bucket,
		}
		if s3prefix != "" {
			p["prefix"] = s3prefix
		}
		pipes = append(pipes, CreatePipelineRequest{
			Name:       PipelineDeliverToS3,
			Parameters: p,
		})
	}
	if len(pipes) == 0 {
		pipes = append(pipes, CreatePipelineRequest{Name: PipelineDeliverToDownload})
	}
	return pipes
}
