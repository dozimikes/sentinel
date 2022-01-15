package maxar

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// ListAOIs returns all registered monitoring AOIs.
func (c *Client) ListAOIs(ctx context.Context, status string, limit, offset int) ([]MonitoringAOI, int64, error) {
	if c == nil {
		return nil, 0, ErrClientNotConfigured
	}
	qs := url.Values{}
	if status != "" {
		qs.Set("status", status)
	}
	if limit > 0 {
		qs.Set("limit", fmt.Sprintf("%d", limit))
	}
	if offset > 0 {
		qs.Set("offset", fmt.Sprintf("%d", offset))
	}
	u := APIPathMonitoringAOIs
	if len(qs) > 0 {
		u += "?" + qs.Encode()
	}
	var out struct {
		Items []MonitoringAOI `json:"items"`
		Total int64           `json:"total"`
	}
	if err := c.getJSON(ctx, u, &out); err != nil {
		return nil, 0, fmt.Errorf("list aois: %w", err)
	}
	return out.Items, out.Total, nil
}

// GetAOI fetches a single monitoring AOI by ID.
func (c *Client) GetAOI(ctx context.Context, aoiID string) (*MonitoringAOI, error) {
	if c == nil {
		return nil, ErrClientNotConfigured
	}
	if aoiID == "" {
		return nil, fmt.Errorf("aoi id required")
	}
	var a MonitoringAOI
	if err := c.getJSON(ctx, fmt.Sprintf(APIPathMonitoringAOIWithID, aoiID), &a); err != nil {
		return nil, fmt.Errorf("get aoi %s: %w", aoiID, err)
	}
	return &a, nil
}

// CreateAOI registers a new monitoring AOI. The webhookURL should point to a
// publicly-reachable endpoint on the SENTINEL gateway (see APIPathMonitoringWebhook).
func (c *Client) CreateAOI(ctx context.Context, req *CreateMonitoringAOI) (*MonitoringAOI, error) {
	if c == nil {
		return nil, ErrClientNotConfigured
	}
	if req == nil {
		return nil, fmt.Errorf("request required")
	}
	if req.Name == "" {
		return nil, fmt.Errorf("aoi name required")
	}
	if req.AOI == nil && req.GeometryWKT == "" {
		return nil, fmt.Errorf("aoi bbox or geometry_wkt required")
	}
	if req.AOI != nil && !req.AOI.Valid() {
		return nil, fmt.Errorf("invalid aoi bbox")
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal aoi req: %w", err)
	}
	httpReq, err := c.newAuthRequest(ctx, http.MethodPost, c.baseURL+APIPathMonitoringAOIs, body)
	if err != nil {
		return nil, fmt.Errorf("build aoi req: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := c.do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("create aoi: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, readHTTPError(resp, "create aoi")
	}
	var a MonitoringAOI
	if err := json.NewDecoder(resp.Body).Decode(&a); err != nil {
		return nil, fmt.Errorf("decode aoi resp: %w", err)
	}
	return &a, nil
}

// UpdateAOIStatus sets an AOI to active/paused/cancelled.
func (c *Client) UpdateAOIStatus(ctx context.Context, aoiID, status string) (*MonitoringAOI, error) {
	if c == nil {
		return nil, ErrClientNotConfigured
	}
	if aoiID == "" {
		return nil, fmt.Errorf("aoi id required")
	}
	switch status {
	case MonitoringStatusActive, MonitoringStatusPaused, MonitoringStatusCancelled:
	default:
		return nil, fmt.Errorf("invalid status %q", status)
	}
	body, err := json.Marshal(map[string]string{"status": status})
	if err != nil {
		return nil, fmt.Errorf("marshal status: %w", err)
	}
	httpReq, err := c.newAuthRequest(ctx, http.MethodPatch, c.baseURL+fmt.Sprintf(APIPathMonitoringAOIWithID, aoiID), body)
	if err != nil {
		return nil, fmt.Errorf("build status req: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := c.do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("update aoi status: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, readHTTPError(resp, "update aoi "+aoiID)
	}
	var a MonitoringAOI
	if err := json.NewDecoder(resp.Body).Decode(&a); err != nil {
		return nil, fmt.Errorf("decode aoi resp: %w", err)
	}
	return &a, nil
}

// DeleteAOI removes a monitoring AOI completely.
func (c *Client) DeleteAOI(ctx context.Context, aoiID string) error {
	if c == nil {
		return ErrClientNotConfigured
	}
	if aoiID == "" {
		return fmt.Errorf("aoi id required")
	}
	httpReq, err := c.newAuthRequest(ctx, http.MethodDelete, c.baseURL+fmt.Sprintf(APIPathMonitoringAOIWithID, aoiID), nil)
	if err != nil {
		return fmt.Errorf("build delete req: %w", err)
	}
	resp, err := c.do(httpReq)
	if err != nil {
		return fmt.Errorf("delete aoi: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return readHTTPError(resp, "delete aoi "+aoiID)
	}
	return nil
}

// ListAlerts returns alerts for an AOI or all AOIs if aoiID is empty.
func (c *Client) ListAlerts(ctx context.Context, aoiID, severity, since string, acknowledgedOnly, unacknowledgedOnly bool, limit, offset int) ([]MonitoringAlert, int64, error) {
	if c == nil {
		return nil, 0, ErrClientNotConfigured
	}
	qs := url.Values{}
	if aoiID != "" {
		qs.Set("aoi_id", aoiID)
	}
	if severity != "" {
		switch severity {
		case AlertSeverityLow, AlertSeverityMedium, AlertSeverityHigh, AlertSeverityCritical:
		default:
			return nil, 0, fmt.Errorf("invalid severity %q", severity)
		}
		qs.Set("severity", severity)
	}
	if since != "" {
		qs.Set("since", since)
	}
	if acknowledgedOnly && unacknowledgedOnly {
		return nil, 0, fmt.Errorf("acknowledgedOnly and unacknowledgedOnly are mutually exclusive")
	}
	if acknowledgedOnly {
		qs.Set("acknowledged", "true")
	} else if unacknowledgedOnly {
		qs.Set("acknowledged", "false")
	}
	if limit > 0 {
		qs.Set("limit", fmt.Sprintf("%d", limit))
	}
	if offset > 0 {
		qs.Set("offset", fmt.Sprintf("%d", offset))
	}
	u := APIPathMonitoringAlerts
	if len(qs) > 0 {
		u += "?" + qs.Encode()
	}
	var out struct {
		Items []MonitoringAlert `json:"items"`
		Total int64             `json:"total"`
	}
	if err := c.getJSON(ctx, u, &out); err != nil {
		return nil, 0, fmt.Errorf("list alerts: %w", err)
	}
	return out.Items, out.Total, nil
}

// AcknowledgeAlert marks an alert as acknowledged (removed from triage queue).
func (c *Client) AcknowledgeAlert(ctx context.Context, alertID string) (*MonitoringAlert, error) {
	if c == nil {
		return nil, ErrClientNotConfigured
	}
	if alertID == "" {
		return nil, fmt.Errorf("alert id required")
	}
	httpReq, err := c.newAuthRequest(ctx, http.MethodPost,
		c.baseURL+APIPathMonitoringAlerts+"/"+alertID+"/acknowledge", []byte(`{}`))
	if err != nil {
		return nil, fmt.Errorf("build ack req: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := c.do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("acknowledge alert: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, readHTTPError(resp, "ack alert "+alertID)
	}
	var a MonitoringAlert
	if err := json.NewDecoder(resp.Body).Decode(&a); err != nil {
		return nil, fmt.Errorf("decode ack resp: %w", err)
	}
	return &a, nil
}
