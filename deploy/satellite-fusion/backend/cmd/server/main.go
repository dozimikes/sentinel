package main

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/survetic/sentinel/satellite-fusion/auth"
	"github.com/survetic/sentinel/satellite-fusion/db"
)

// DeviceType defines the tactical asset classification
type DeviceType string

const (
	DeviceDrone  DeviceType = "DRONE"
	DeviceCCTV   DeviceType = "CCTV"
	DeviceMobile DeviceType = "MOBILE"
)

// TacticalAsset represents a live sensor connected to the command grid
type TacticalAsset struct {
	ID        string     `json:"id"`
	Type      DeviceType `json:"type"`
	Latitude  float64    `json:"latitude"`
	Longitude float64    `json:"longitude"`
	StreamURL string     `json:"stream_url"`
	IsActive  bool       `json:"is_active"`
}

// AnomalyAlert matches incoming Satellite/SAR analytics telemetry
type AnomalyAlert struct {
	SourceID  string  `json:"source_id"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	RadiusKM  float64 `json:"radius_km"`
}

// BreachAlert represents an unauthorized target identified by computer vision
type BreachAlert struct {
	AssetID         string  `json:"asset_id"`
	DetectedEntity  string  `json:"detected_entity"`
	ConfidenceScore float64 `json:"confidence_score"`
	Timestamp       string  `json:"timestamp"`
	Latitude        float64 `json:"latitude,omitempty"`
	Longitude       float64 `json:"longitude,omitempty"`
}

// TelemetryHub manages connected authenticated WebSocket operators
type TelemetryHub struct {
	clients map[*websocket.Conn]bool
	mu      sync.RWMutex
}

func NewTelemetryHub() *TelemetryHub {
	return &TelemetryHub{
		clients: make(map[*websocket.Conn]bool),
	}
}

func (h *TelemetryHub) Register(conn *websocket.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.clients[conn] = true
}

func (h *TelemetryHub) Unregister(conn *websocket.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.clients, conn)
}

func (h *TelemetryHub) BroadcastTelemetry(msgType string, payload interface{}) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	envelope := map[string]interface{}{
		"type":      msgType,
		"payload":   payload,
		"timestamp": time.Now().UTC().Format(time.RFC3339),
	}

	data, err := json.Marshal(envelope)
	if err != nil {
		return
	}

	for conn := range h.clients {
		_ = conn.WriteMessage(websocket.TextMessage, data)
	}
}

// CommandCenterTracker holds all physical tactical assets in memory
type CommandCenterTracker struct {
	assets map[string]*TacticalAsset
	mu     sync.RWMutex
}

func calculateDistance(lat1, lon1, lat2, lon2 float64) float64 {
	const earthRadius = 6371.0 // Kilometers
	dLat := (lat2 - lat1) * math.Pi / 180.0
	dLon := (lon2 - lon1) * math.Pi / 180.0
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*math.Pi/180.0)*math.Cos(lat2*math.Pi/180.0)*
			math.Sin(dLon/2)*math.Sin(dLon/2)
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	return earthRadius * c
}

func (cc *CommandCenterTracker) FindLocalAssets(alert AnomalyAlert) []*TacticalAsset {
	cc.mu.RLock()
	defer cc.mu.RUnlock()
	var matchingAssets []*TacticalAsset
	for _, asset := range cc.assets {
		if asset.IsActive {
			dist := calculateDistance(alert.Latitude, alert.Longitude, asset.Latitude, asset.Longitude)
			if dist <= alert.RadiusKM {
				matchingAssets = append(matchingAssets, asset)
			}
		}
	}
	return matchingAssets
}

func (cc *CommandCenterTracker) GetAllAssets() []*TacticalAsset {
	cc.mu.RLock()
	defer cc.mu.RUnlock()
	var all []*TacticalAsset
	for _, asset := range cc.assets {
		all = append(all, asset)
	}
	return all
}

// InferenceBridge streams raw frames over Unix Domain Socket to Python YOLO
type InferenceBridge struct {
	socketPath string
	listener   net.Listener
	conn       net.Conn
	mu         sync.Mutex
}

func NewInferenceBridge(path string) *InferenceBridge {
	_ = os.Remove(path)
	return &InferenceBridge{socketPath: path}
}

func (b *InferenceBridge) Start() error {
	// If running in Windows native without unix sockets, safely degrade or handle IPC
	l, err := net.Listen("unix", b.socketPath)
	if err != nil {
		log.Printf("[IPC BRIDGE] Unix Domain Socket listen warning: %v (skipping socket or emulating)", err)
		return err
	}
	b.listener = l
	go func() {
		for {
			conn, err := b.listener.Accept()
			if err != nil {
				return
			}
			b.mu.Lock()
			b.conn = conn
			b.mu.Unlock()
			log.Printf("🤖 [IPC BRIDGE] Python YOLO inference worker connected to socket: %s", b.socketPath)
		}
	}()
	return nil
}

func (b *InferenceBridge) ShipFrameToPython(frame []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.conn == nil || len(frame) == 0 {
		return
	}
	lengthHeader := make([]byte, 4)
	length := uint32(len(frame))
	lengthHeader[0] = byte(length >> 24)
	lengthHeader[1] = byte(length >> 16)
	lengthHeader[2] = byte(length >> 8)
	lengthHeader[3] = byte(length)
	_, _ = b.conn.Write(lengthHeader)
	_, _ = b.conn.Write(frame)
}

// DispatchSMSNotification sends critical alerts via SMS gateway
func DispatchSMSNotification(alert BreachAlert, recipientPhone string) {
	accountSid := os.Getenv("TWILIO_ACCOUNT_SID")
	authToken := os.Getenv("TWILIO_AUTH_TOKEN")
	fromNumber := os.Getenv("TWILIO_FROM_PHONE")

	if accountSid == "" || authToken == "" {
		log.Printf("📱 [SMS SIMULATION] To: %s | ALERT: %s detected by %s (Confidence: %.1f%%)",
			recipientPhone, alert.DetectedEntity, alert.AssetID, alert.ConfidenceScore)
		return
	}

	apiURL := fmt.Sprintf("https://api.twilio.com/2010-04-01/Accounts/%s/Messages.json", accountSid)
	smsBody := fmt.Sprintf("🚨 PERIMETER BREACH IN NIGERIA OPERATIONS GRID: %s detected by sensor %s with %0.1f%% confidence.",
		alert.DetectedEntity, alert.AssetID, alert.ConfidenceScore)

	msgData := url.Values{}
	msgData.Set("To", recipientPhone)
	msgData.Set("From", fromNumber)
	msgData.Set("Body", smsBody)

	req, err := http.NewRequest("POST", apiURL, strings.NewReader(msgData.Encode()))
	if err != nil {
		return
	}
	req.SetBasicAuth(accountSid, authToken)
	req.Header.Add("Content-Type", "application/x-www-form-urlencoded")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err == nil {
		defer resp.Body.Close()
		log.Printf("[NOTIFICATION SYSTEM] SMS Breach dispatch sent successfully to security hub: %s", recipientPhone)
	}
}

func main() {
	log.Println("🛰️ Initializing Nigeria Hierarchical Sensor Fusion Command Gateway...")

	dbConnStr := os.Getenv("DB_CONNECTION")
	if dbConnStr == "" {
		dbConnStr = "postgres://command_admin:SecretProductionPassword123@localhost:5432/nigeria_surveillance_grid?sslmode=disable"
	}
	dbStore, _ := db.NewDatabaseStore(dbConnStr)

	tracker := &CommandCenterTracker{
		assets: make(map[string]*TacticalAsset),
	}

	// Mock high-value tactical assets across Nigeria (Abuja, Lagos, Port Harcourt, Maiduguri)
	tracker.assets["DRONE-SURVEILLANCE-01"] = &TacticalAsset{"DRONE-SURVEILLANCE-01", DeviceDrone, 9.0765, 7.3986, "ws://localhost:8080/ws?stream=CAM-001", true}
	tracker.assets["CCTV-ABUJA-102"] = &TacticalAsset{"CCTV-ABUJA-102", DeviceCCTV, 9.0820, 7.4100, "rtsp://cctv102.local/h264", true}
	tracker.assets["CCTV-MAIDUGURI-201"] = &TacticalAsset{"CCTV-MAIDUGURI-201", DeviceCCTV, 11.8333, 13.1500, "rtsp://cctv201.local/h264", true}
	tracker.assets["DRONE-LAGOS-02"] = &TacticalAsset{"DRONE-LAGOS-02", DeviceDrone, 6.5244, 3.3792, "ws://localhost:8080/ws?stream=CAM-002", true}
	tracker.assets["MOBILE-PATROL-07"] = &TacticalAsset{"MOBILE-PATROL-07", DeviceMobile, 9.0600, 7.4200, "ws://localhost:8080/ws?stream=CAM-003", true}

	hub := NewTelemetryHub()

	ipcSocketPath := os.Getenv("IPC_SOCKET_PATH")
	if ipcSocketPath == "" {
		ipcSocketPath = "/tmp/sentinel_ipc/cctv_inference.sock"
	}
	inferenceBridge := NewInferenceBridge(ipcSocketPath)
	_ = inferenceBridge.Start()

	// 1. Auth Endpoint: Issue Operator Token
	http.HandleFunc("/api/v1/auth/token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		if r.Method == http.MethodOptions {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		token, err := auth.GenerateToken("COMMANDER-HQ-ABUJA", auth.RoleCommander, 5, 8*time.Hour)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"access_token": token,
			"token_type":   "Bearer",
			"expires_in":   28800,
			"operator":     "COMMANDER-HQ-ABUJA",
			"role":         "ROLE_COMMANDER",
		})
	})

	// 2. Real-Time Telemetry Stream via Authenticated WebSocket
	http.HandleFunc("/api/v1/telemetry-stream", func(w http.ResponseWriter, r *http.Request) {
		conn, claims, err := auth.AuthenticateWSConnection(w, r)
		if err != nil {
			log.Printf("[AUTH REJECTED] Remote: %s, Error: %v", r.RemoteAddr, err)
			return
		}
		defer conn.Close()

		hub.Register(conn)
		defer hub.Unregister(conn)

		log.Printf("🔒 [AUTHENTICATED OPERATOR] %s (Role: %s, Level: %d) connected.", claims.OperatorID, claims.Role, claims.Clearance)

		// Send initial asset snapshot
		initAssets := tracker.GetAllAssets()
		_ = conn.WriteJSON(map[string]interface{}{
			"type":      "ASSET_UPDATE",
			"payload":   initAssets,
			"timestamp": time.Now().UTC().Format(time.RFC3339),
		})

		for {
			_, _, err := conn.ReadMessage()
			if err != nil {
				break
			}
		}
	})

	// 3. Satellite Macro Ingestion Trigger
	http.HandleFunc("/api/v1/satellite-trigger", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if r.Method != http.MethodPost {
			http.Error(w, "Invalid method", http.StatusMethodNotAllowed)
			return
		}

		var alert AnomalyAlert
		if err := json.NewDecoder(r.Body).Decode(&alert); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		localAssets := tracker.FindLocalAssets(alert)
		log.Printf("🛰️ [MACRO ALERT] Source: %s at (%.4f, %.4f), Radius: %.1f km. Found %d tactical assets.",
			alert.SourceID, alert.Latitude, alert.Longitude, alert.RadiusKM, len(localAssets))

		// Broadcast satellite alert envelope to command UI
		hub.BroadcastTelemetry("SATELLITE_ALERT", map[string]interface{}{
			"id":        alert.SourceID,
			"latitude":  alert.Latitude,
			"longitude": alert.Longitude,
			"radius_km": alert.RadiusKM,
			"assets":    localAssets,
		})

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status":            "DISPATCHED",
			"alert":             alert,
			"dispatched_assets": localAssets,
		})
	})

	// 4. Perimeter Breach Handler from AI Computer Vision Worker
	http.HandleFunc("/api/v1/perimeter-breach", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if r.Method != http.MethodPost {
			http.Error(w, "Invalid method", http.StatusMethodNotAllowed)
			return
		}

		var alert BreachAlert
		if err := json.NewDecoder(r.Body).Decode(&alert); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		// Fill coordinates from tracker if available
		tracker.mu.RLock()
		if asset, exists := tracker.assets[alert.AssetID]; exists {
			alert.Latitude = asset.Latitude
			alert.Longitude = asset.Longitude
		} else {
			alert.Latitude = 9.0765
			alert.Longitude = 7.3986
		}
		tracker.mu.RUnlock()

		log.Printf("🚨 [CRITICAL BREACH] Sensor %s flagged %s (%.1f%%)", alert.AssetID, alert.DetectedEntity, alert.ConfidenceScore)

		// 1. Broadcast to React Operator UI
		hub.BroadcastTelemetry("CRITICAL_BREACH", alert)

		// 2. Persist to PostGIS Spatial Database
		if dbStore != nil {
			_ = dbStore.LogBreachEvent(alert.AssetID, alert.DetectedEntity, alert.ConfidenceScore, alert.Latitude, alert.Longitude)
		}

		// 3. Dispatch automated SMS notification
		go DispatchSMSNotification(alert, "+2348000000000")

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"LOGGED_AND_BROADCAST"}`))
	})

	// 5. PostGIS Proximity Analytics Endpoint
	http.HandleFunc("/api/v1/analytics/nearby-breaches", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		latStr := r.URL.Query().Get("lat")
		lonStr := r.URL.Query().Get("lon")
		distStr := r.URL.Query().Get("radius_m")

		lat, _ := strconv.ParseFloat(latStr, 64)
		lon, _ := strconv.ParseFloat(lonStr, 64)
		radiusM, _ := strconv.ParseFloat(distStr, 64)
		if radiusM == 0 {
			radiusM = 10000 // default 10 km
		}

		breaches, err := dbStore.QueryBreachesNearPoint(lat, lon, radiusM)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(breaches)
	})

	// Background telemetry simulation loop for Abuja Drone flight path
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		var angle float64 = 0.0
		for range ticker.C {
			angle += 0.05
			tracker.mu.Lock()
			if drone, ok := tracker.assets["DRONE-SURVEILLANCE-01"]; ok {
				drone.Latitude = 9.0765 + (0.015 * math.Sin(angle))
				drone.Longitude = 7.3986 + (0.015 * math.Cos(angle))
			}
			assetsList := make([]*TacticalAsset, 0, len(tracker.assets))
			for _, a := range tracker.assets {
				assetsList = append(assetsList, a)
			}
			tracker.mu.Unlock()

			hub.BroadcastTelemetry("ASSET_UPDATE", assetsList)
		}
	}()

	port := os.Getenv("PORT")
	if port == "" {
		port = "7070"
	}

	log.Printf("🛡️ Command Center Sensor Fusion API online on :%s", port)
	log.Fatal(http.ListenAndServe(":"+port, nil))
}
