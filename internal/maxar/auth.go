package maxar

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

func (c *Client) CreateAPIKey(ctx context.Context, req *CreateAPIKeyRequest) (*APIKey, error) {
	if req == nil || req.Name == "" {
		return nil, errors.New("maxar: api key name is required")
	}
	if c.authMode != AuthModeBearer {
		return nil, errors.New("maxar: creating API keys requires bearer auth (username/password)")
	}
	if req.ExpirationDate == "" {
		t := time.Now().UTC().AddDate(0, 0, 180)
		req.ExpirationDate = t.Format("2006-01-02T15:04:05")
	}
	var out APIKey
	if _, err := c.Do(ctx, http.MethodPost, APIPathAuthKeyV2, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ListAPIKeys(ctx context.Context) ([]APIKey, error) {
	if c.authMode != AuthModeBearer {
		return nil, errors.New("maxar: listing API keys requires bearer auth")
	}
	var out []APIKey
	if _, err := c.Do(ctx, http.MethodGet, APIPathAuthKeyV2, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) RevokeAPIKey(ctx context.Context, keyID string) error {
	if c.authMode != AuthModeBearer {
		return errors.New("maxar: revoking API keys requires bearer auth")
	}
	if keyID == "" {
		return errors.New("maxar: key id is required")
	}
	path := fmt.Sprintf("%s/%s", APIPathAuthKeyV2, keyID)
	_, err := c.Do(ctx, http.MethodDelete, path, nil, nil)
	return err
}
