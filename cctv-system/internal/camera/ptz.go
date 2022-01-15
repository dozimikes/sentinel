package camera

import (
	"fmt"
	"net/http"
	"net/url"
	"time"

	"go.uber.org/zap"

	"github.com/survetic/sentinel/cctv-system/pkg/utils"
)

// PTZCommand represents a Pan-Tilt-Zoom movement command.
type PTZCommand struct {
	Pan      float64       // -1.0 (left) … +1.0 (right)
	Tilt     float64       // -1.0 (down) … +1.0 (up)
	Zoom     float64       // -1.0 (out)  … +1.0 (in)
	Duration time.Duration // 0 = continuous until Stop()
}

// PTZPreset is a stored camera position.
type PTZPreset struct {
	ID   int
	Name string
}

// PTZProvider is the interface a PTZ implementation must satisfy.
// PTZController implements all five methods.
type PTZProvider interface {
	Move(cmd PTZCommand) error
	Stop() error
	GotoPreset(presetID int) error
	SetPreset(presetID int, name string) error
	ListPresets() ([]PTZPreset, error)
}

// PTZController sends PTZ commands to an IP camera via its HTTP CGI interface.
// It implements PTZProvider.
type PTZController struct {
	cameraID   string
	baseURL    string
	username   string
	password   string
	httpClient *http.Client
	log        *zap.Logger
}

// Compile-time assertion that PTZController satisfies PTZProvider.
var _ PTZProvider = (*PTZController)(nil)

// NewPTZController creates a PTZ controller.
// baseURL should be the camera's base HTTP address, e.g. "http://192.168.1.100".
func NewPTZController(cameraID, baseURL, username, password string) *PTZController {
	return &PTZController{
		cameraID:   cameraID,
		baseURL:    baseURL,
		username:   username,
		password:   password,
		httpClient: &http.Client{Timeout: 5 * time.Second},
		log:        utils.Named("camera.ptz").With(zap.String("camera_id", cameraID)),
	}
}

// Move sends a continuous PTZ movement. Pan/Tilt/Zoom are clamped to [-1, 1].
func (p *PTZController) Move(cmd PTZCommand) error {
	params := url.Values{}
	params.Set("action", "start")
	params.Set("channel", "0")
	params.Set("code", "DirectionMove")
	params.Set("arg1", fmt.Sprintf("%.4f", clamp(cmd.Pan, -1, 1)))
	params.Set("arg2", fmt.Sprintf("%.4f", clamp(cmd.Tilt, -1, 1)))
	params.Set("arg3", fmt.Sprintf("%.4f", clamp(cmd.Zoom, -1, 1)))

	if err := p.cgiRequest("/cgi-bin/ptz.cgi", params); err != nil {
		return fmt.Errorf("ptz move camera=%s: %w", p.cameraID, err)
	}
	if cmd.Duration > 0 {
		time.AfterFunc(cmd.Duration, func() {
			if err := p.Stop(); err != nil {
				p.log.Warn("auto-stop failed", zap.Error(err))
			}
		})
	}
	return nil
}

// Stop halts all PTZ movement.
func (p *PTZController) Stop() error {
	params := url.Values{}
	params.Set("action", "stop")
	params.Set("channel", "0")
	params.Set("code", "DirectionMove")
	if err := p.cgiRequest("/cgi-bin/ptz.cgi", params); err != nil {
		return fmt.Errorf("ptz stop camera=%s: %w", p.cameraID, err)
	}
	return nil
}

// GotoPreset moves the camera to a stored preset position.
func (p *PTZController) GotoPreset(presetID int) error {
	params := url.Values{}
	params.Set("action", "goto")
	params.Set("channel", "0")
	params.Set("code", "GotoPreset")
	params.Set("arg1", fmt.Sprintf("%d", presetID))
	if err := p.cgiRequest("/cgi-bin/ptz.cgi", params); err != nil {
		return fmt.Errorf("ptz goto preset %d camera=%s: %w", presetID, p.cameraID, err)
	}
	p.log.Info("moved to preset", zap.Int("preset_id", presetID))
	return nil
}

// SetPreset saves the current position as a named preset.
func (p *PTZController) SetPreset(presetID int, name string) error {
	params := url.Values{}
	params.Set("action", "set")
	params.Set("channel", "0")
	params.Set("code", "SetPreset")
	params.Set("arg1", fmt.Sprintf("%d", presetID))
	params.Set("arg2", name)
	if err := p.cgiRequest("/cgi-bin/ptz.cgi", params); err != nil {
		return fmt.Errorf("ptz set preset %d camera=%s: %w", presetID, p.cameraID, err)
	}
	return nil
}

// ListPresets returns all stored presets.
// TODO: parse /cgi-bin/ptz.cgi?action=list XML/JSON response.
func (p *PTZController) ListPresets() ([]PTZPreset, error) {
	p.log.Debug("ListPresets called (stub)")
	return []PTZPreset{}, nil
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

func (p *PTZController) cgiRequest(path string, params url.Values) error {
	reqURL := p.baseURL + path + "?" + params.Encode()
	req, err := http.NewRequest(http.MethodGet, reqURL, nil)
	if err != nil {
		return err
	}
	if p.username != "" {
		req.SetBasicAuth(p.username, p.password)
	}
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("HTTP GET %s: %w", reqURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("camera returned HTTP %d for %s", resp.StatusCode, path)
	}
	return nil
}

func clamp(v, min, max float64) float64 {
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}
