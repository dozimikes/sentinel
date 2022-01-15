// Package websocket implements the WebSocket hub, client management and
// message protocol for real-time stream status and event delivery.
package websocket

import "encoding/json"

// MessageType identifies the kind of WebSocket message.
type MessageType string

const (
	MsgTypeStreamStatus  MessageType = "stream_status"
	MsgTypeMotionEvent   MessageType = "motion_event"
	MsgTypeAIDetection   MessageType = "ai_detection"
	MsgTypeAlert         MessageType = "alert"
	MsgTypeCameraAdded   MessageType = "camera_added"
	MsgTypeCameraRemoved MessageType = "camera_removed"
	MsgTypePing          MessageType = "ping"
	MsgTypePong          MessageType = "pong"
	MsgTypeError         MessageType = "error"
)

// Message is the top-level WebSocket envelope.
type Message struct {
	Type      MessageType     `json:"type"`
	CameraID  string          `json:"camera_id,omitempty"`
	Timestamp int64           `json:"ts"` // Unix milliseconds
	Payload   json.RawMessage `json:"payload,omitempty"`
}

// StreamStatusPayload is the payload for MsgTypeStreamStatus messages.
type StreamStatusPayload struct {
	Status      string `json:"status"`
	ConnectedAt int64  `json:"connected_at,omitempty"` // Unix seconds
	LastError   string `json:"last_error,omitempty"`
	PacketsRx   uint64 `json:"packets_rx"`
	FramesDec   uint64 `json:"frames_decoded"`
}

// MotionEventPayload is the payload for motion detection events.
type MotionEventPayload struct {
	Zone       string  `json:"zone,omitempty"`
	Confidence float64 `json:"confidence"`
	RegionX    int     `json:"region_x"`
	RegionY    int     `json:"region_y"`
	RegionW    int     `json:"region_w"`
	RegionH    int     `json:"region_h"`
}

// AIDetectionPayload is the payload for object/face detection results.
type AIDetectionPayload struct {
	Label      string  `json:"label"`
	Confidence float64 `json:"confidence"`
	BBoxX      int     `json:"bbox_x"`
	BBoxY      int     `json:"bbox_y"`
	BBoxW      int     `json:"bbox_w"`
	BBoxH      int     `json:"bbox_h"`
}

// AlertPayload carries alert notification data.
type AlertPayload struct {
	AlertID  string `json:"alert_id"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Channel  string `json:"channel,omitempty"`
}

// ErrorPayload is sent to a client when a request fails.
type ErrorPayload struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// NewMessage encodes payload p as JSON and returns a ready-to-send Message.
func NewMessage(t MessageType, cameraID string, tsMs int64, p any) (Message, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return Message{}, err
	}
	return Message{
		Type:      t,
		CameraID:  cameraID,
		Timestamp: tsMs,
		Payload:   raw,
	}, nil
}

// Encode serialises a Message to JSON bytes.
func (m Message) Encode() ([]byte, error) {
	return json.Marshal(m)
}
