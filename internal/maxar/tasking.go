package maxar

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// ListTasks returns paginated tasking requests. Status filters apply task-level
// statuses: submitted/accepted/scheduled/acquired/delivered/rejected/cancelled
func (c *Client) ListTasks(ctx context.Context, status, tier string, sinceDate, untilDate string, limit, offset int) ([]TaskingRequest, int64, error) {
	if c == nil {
		return nil, 0, ErrClientNotConfigured
	}
	qs := url.Values{}
	if status != "" {
		qs.Set("status", status)
	}
	if tier != "" {
		qs.Set("tier", tier)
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
	u := APIPathTasking
	if len(qs) > 0 {
		u += "?" + qs.Encode()
	}
	var out struct {
		Items []TaskingRequest `json:"items"`
		Total int64            `json:"total"`
	}
	if err := c.getJSON(ctx, u, &out); err != nil {
		return nil, 0, fmt.Errorf("list tasks: %w", err)
	}
	return out.Items, out.Total, nil
}

// GetTask fetches a single tasking request.
func (c *Client) GetTask(ctx context.Context, taskID string) (*TaskingRequest, error) {
	if c == nil {
		return nil, ErrClientNotConfigured
	}
	if taskID == "" {
		return nil, fmt.Errorf("task id required")
	}
	var t TaskingRequest
	if err := c.getJSON(ctx, fmt.Sprintf(APIPathTaskingWithID, taskID), &t); err != nil {
		return nil, fmt.Errorf("get task %s: %w", taskID, err)
	}
	return &t, nil
}

// CreateTask submits a new collection task. Returns 202 Accepted with the
// task entity populated with a generated ID and status="submitted".
//
// Tier validation:
//   - FastView: priority collection (90% 1-day revisit, SLA-backed)
//   - FlexView: best-effort within the window (cheaper)
func (c *Client) CreateTask(ctx context.Context, req *CreateTaskingRequest) (*TaskingRequest, error) {
	if c == nil {
		return nil, ErrClientNotConfigured
	}
	if req == nil {
		return nil, fmt.Errorf("request required")
	}
	if req.Name == "" {
		return nil, fmt.Errorf("task name required")
	}
	if req.Tier != TaskingTierFastView && req.Tier != TaskingTierFlexView {
		return nil, fmt.Errorf("invalid tier %q; use %s or %s", req.Tier, TaskingTierFastView, TaskingTierFlexView)
	}
	if req.AOI == nil && req.GeometryWKT == "" {
		return nil, fmt.Errorf("aoi bbox or geometry_wkt required")
	}
	if req.AOI != nil && !req.AOI.Valid() {
		return nil, fmt.Errorf("invalid aoi bbox")
	}
	if req.StartDate.IsZero() {
		return nil, fmt.Errorf("start_date required")
	}
	if req.EndDate.IsZero() {
		return nil, fmt.Errorf("end_date required")
	}
	if req.EndDate.Before(req.StartDate) {
		return nil, fmt.Errorf("end_date must be after start_date")
	}
	if req.GroundResolutionM > 0 && req.GroundResolutionM < 0.30 {
		return nil, fmt.Errorf("ground_resolution_m minimum 0.30 for WorldView constellation")
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal task req: %w", err)
	}
	httpReq, err := c.newAuthRequest(ctx, http.MethodPost, c.baseURL+APIPathTasking, body)
	if err != nil {
		return nil, fmt.Errorf("build task req: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := c.do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("create task: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, readHTTPError(resp, "create task")
	}
	var t TaskingRequest
	if err := json.NewDecoder(resp.Body).Decode(&t); err != nil {
		return nil, fmt.Errorf("decode task resp: %w", err)
	}
	return &t, nil
}

// CancelTask cancels a submitted tasking request that hasn't been acquired yet.
func (c *Client) CancelTask(ctx context.Context, taskID string, reason string) (*TaskingRequest, error) {
	if c == nil {
		return nil, ErrClientNotConfigured
	}
	if taskID == "" {
		return nil, fmt.Errorf("task id required")
	}
	payload := map[string]string{}
	if reason != "" {
		payload["reason"] = reason
	}
	var body []byte
	if len(payload) > 0 {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("marshal cancel req: %w", err)
		}
		body = b
	}
	httpReq, err := c.newAuthRequest(ctx, http.MethodDelete, c.baseURL+fmt.Sprintf(APIPathTaskingWithID, taskID), body)
	if err != nil {
		return nil, fmt.Errorf("build cancel req: %w", err)
	}
	if len(body) > 0 {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("cancel task: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, readHTTPError(resp, "cancel task "+taskID)
	}
	var t TaskingRequest
	if err := json.NewDecoder(resp.Body).Decode(&t); err != nil {
		return nil, fmt.Errorf("decode task resp: %w", err)
	}
	return &t, nil
}
