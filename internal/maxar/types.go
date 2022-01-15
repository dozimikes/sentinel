package maxar

import "time"

const (
	DefaultBaseURL    = "https://api.maxar.com"
	DefaultTokenURL   = "https://account.maxar.com/auth/realms/mds/protocol/openid-connect/token"
	DefaultAPIVersion = "v1"

	APIPathAuthKeyV2 = "/api-key/api/v2/api-key"
	APIPathDiscovery = "/discovery/%s/search"
	APIPathAnalytics = "/analytics/raster/%s"

	// ─── Streaming (Imagery / Basemap / 3D) OGC endpoints ────────────────
	APIPathStreamWMTS   = "/streaming/%s/wmts/v1" // %s = imagery | basemap | 3d
	APIPathStreamWMS    = "/streaming/%s/wms/v1"
	APIPathStreamWFS    = "/streaming/%s/wfs/v1"
	APIPathStreamTile   = "/streaming/%s/ogc/tile/%s/%d/%d/%d" // %s = surface, %s = layer, z, x, y
	APIPath3DSM         = "/streaming/3d/terrain/v1/tileset.json"
	LayerVividStandard  = "VividStandard"
	LayerVividAdvanced  = "VividAdvanced"
	LayerVividBasemap   = "VividBasemap"
	LayerArchiveImagery = "ArchiveImagery"
	SurfaceImagery      = "imagery"
	SurfaceBasemap      = "basemap"
	Surface3D           = "3d"
	WMTSVersion         = "1.0.0"
	WMSVersion          = "1.3.0"

	// ─── Ordering ──────────────────────────────────────────────────────────
	APIPathOrdering           = "/ordering/v2/orders"
	APIPathOrderingWithID     = "/ordering/v2/orders/%s"
	PipelineDeliverToS3       = "deliver_to_s3"
	PipelineDeliverToDownload = "deliver_to_download"
	PipelineImageChipping     = "image_chipping"
	OrderStatusPending        = "pending"
	OrderStatusAccepted       = "accepted"
	OrderStatusInProgress     = "in_progress"
	OrderStatusDelivered      = "delivered"
	OrderStatusFailed         = "failed"
	OrderStatusCancelled      = "cancelled"

	// ─── Tasking ───────────────────────────────────────────────────────────
	APIPathTasking         = "/tasking/v1/tasks"
	APIPathTaskingWithID   = "/tasking/v1/tasks/%s"
	TaskingTierFastView    = "FastView"
	TaskingTierFlexView    = "FlexView"
	TaskingStatusSubmitted = "submitted"
	TaskingStatusAccepted  = "accepted"
	TaskingStatusScheduled = "scheduled"
	TaskingStatusAcquired  = "acquired"
	TaskingStatusDelivered = "delivered"
	TaskingStatusRejected  = "rejected"
	TaskingStatusCancelled = "cancelled"

	// ─── Monitoring (AOI Alerts) ───────────────────────────────────────────
	APIPathMonitoringAOIs      = "/monitoring/v1/aois"
	APIPathMonitoringAOIWithID = "/monitoring/v1/aois/%s"
	APIPathMonitoringAlerts    = "/monitoring/v1/alerts"
	APIPathMonitoringWebhook   = "/webhooks/maxar/monitor"
	MonitoringStatusActive     = "active"
	MonitoringStatusPaused     = "paused"
	MonitoringStatusCancelled  = "cancelled"
	AlertSeverityLow           = "low"
	AlertSeverityMedium        = "medium"
	AlertSeverityHigh          = "high"
	AlertSeverityCritical      = "critical"

	// ─── Collections (already used in code; keep central) ──────────────────
	CollectionArchiveImagery = "archive"
	CollectionVividBasemap   = "vivid"
	CollectionChangeMonitor  = "changemonitor"

	// ─── Vault mount path for Maxar secrets ────────────────────────────────
	VaultSecretMountPath = "secret/data/sentinel/third-party/maxar"
)

type TokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
	Scope       string `json:"scope,omitempty"`
}

type APIKey struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Description      string    `json:"description,omitempty"`
	APIKey           string    `json:"api_key"`
	ExpirationDate   time.Time `json:"expiration_date"`
	LastModifiedDate time.Time `json:"last_modified_date"`
	CreatedDate      time.Time `json:"created_date"`
}

type CreateAPIKeyRequest struct {
	Name           string `json:"name"`
	Description    string `json:"description,omitempty"`
	ExpirationDate string `json:"expiration_date,omitempty"`
}

type BBox struct {
	MinLon float64 `json:"minlon"`
	MinLat float64 `json:"minlat"`
	MaxLon float64 `json:"maxlon"`
	MaxLat float64 `json:"maxlat"`
}

func (b BBox) Valid() bool {
	return b.MinLon >= -180 && b.MaxLon <= 180 &&
		b.MinLat >= -90 && b.MaxLat <= 90 &&
		b.MinLon < b.MaxLon && b.MinLat < b.MaxLat
}

type DiscoveryRequest struct {
	Collections []string               `json:"collections,omitempty"`
	BBox        *BBox                  `json:"bbox,omitempty"`
	DateTime    string                 `json:"datetime,omitempty"`
	Limit       int                    `json:"limit,omitempty"`
	Query       map[string]interface{} `json:"query,omitempty"`
}

type STACFeature struct {
	ID         string                 `json:"id"`
	Type       string                 `json:"type"`
	Geometry   map[string]interface{} `json:"geometry"`
	BBox       []float64              `json:"bbox"`
	Properties map[string]interface{} `json:"properties"`
	Links      []STACLink             `json:"links"`
	Assets     map[string]STACAsset   `json:"assets,omitempty"`
}

type STACLink struct {
	Rel  string `json:"rel"`
	Href string `json:"href"`
	Type string `json:"type,omitempty"`
}

type STACAsset struct {
	Href  string   `json:"href"`
	Type  string   `json:"type,omitempty"`
	Title string   `json:"title,omitempty"`
	Roles []string `json:"roles,omitempty"`
	Bands []string `json:"bands,omitempty"`
}

type STACSearchResult struct {
	Type           string        `json:"type"`
	Features       []STACFeature `json:"features"`
	Links          []STACLink    `json:"links"`
	NumberMatched  int64         `json:"numberMatched,omitempty"`
	NumberReturned int64         `json:"numberReturned,omitempty"`
}

type RasterAnalyticsRequest struct {
	CatalogID  string            `json:"catalog_id"`
	Function   string            `json:"function"`
	Parameters map[string]string `json:"parameters,omitempty"`
}

type RasterAnalyticsResponse struct {
	AssetURL    string            `json:"asset_url"`
	Function    string            `json:"function"`
	CatalogID   string            `json:"catalog_id"`
	Parameters  map[string]string `json:"parameters,omitempty"`
	GeneratedAt time.Time         `json:"generated_at"`
	Format      string            `json:"format"`
}

type ChangeMonitoringQuery struct {
	AOI          *BBox     `json:"aoi"`
	StartDate    time.Time `json:"start_date"`
	EndDate      time.Time `json:"end_date"`
	Modality     string    `json:"modality"` // EO or SAR
	MinChangePct float64   `json:"min_change_pct,omitempty"`
}

type ChangeAlert struct {
	AlertID      string    `json:"alert_id"`
	CatalogIDOld string    `json:"catalog_id_old"`
	CatalogIDNew string    `json:"catalog_id_new"`
	AcquiredOld  time.Time `json:"acquired_old"`
	AcquiredNew  time.Time `json:"acquired_new"`
	ChangePct    float64   `json:"change_pct"`
	GeometryWKT  string    `json:"geometry_wkt"`
	Modality     string    `json:"modality"`
	Source       string    `json:"source"`
}

// ─── Streaming ─────────────────────────────────────────────────────────────

type WMTSCapabilitiesRequest struct {
	Surface string `json:"surface"` // imagery | basemap | 3d
	Layer   string `json:"layer,omitempty"`
	Format  string `json:"format,omitempty"` // default image/png
}

type TileRequest struct {
	Surface string `json:"surface"`
	Layer   string `json:"layer"`
	Z       int    `json:"z"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
	Format  string `json:"format,omitempty"`
}

type WMTSCapabilitiesResponse struct {
	ServiceIdentification struct {
		ServiceType string `json:"service_type"`
		Title       string `json:"title"`
		Abstract    string `json:"abstract"`
	} `json:"service_identification"`
	Layers         []WMTSTileLayer `json:"layers"`
	TileMatrixSets []TileMatrixSet `json:"tile_matrix_sets"`
}

type WMTSTileLayer struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	Format  string `json:"format"`
	CRS     string `json:"crs"`
	BBox    *BBox  `json:"bbox"`
	MinZoom int    `json:"min_zoom"`
	MaxZoom int    `json:"max_zoom"`
}

type TileMatrixSet struct {
	ID         string       `json:"id"`
	CRS        string       `json:"crs"`
	TileWidth  int          `json:"tile_width"`
	TileHeight int          `json:"tile_height"`
	Matrices   []TileMatrix `json:"matrices"`
}

type TileMatrix struct {
	ID           int       `json:"id"`
	ScaleDenom   float64   `json:"scale_denominator"`
	TopLeft      []float64 `json:"top_left"`
	TileWidth    int       `json:"tile_width"`
	TileHeight   int       `json:"tile_height"`
	MatrixWidth  int       `json:"matrix_width"`
	MatrixHeight int       `json:"matrix_height"`
}

type TerrainTileset3D struct {
	Asset struct {
		Version        string `json:"version"`
		TilesetVersion string `json:"tileset_version,omitempty"`
	} `json:"asset"`
	GeometricError float64 `json:"geometricError"`
	Root           struct {
		BoundingVolume struct {
			Region []float64 `json:"region"`
		} `json:"boundingVolume"`
		GeometricError float64 `json:"geometricError"`
		Refine         string  `json:"refine"`
		Content        struct {
			URI string `json:"uri"`
		} `json:"content"`
	} `json:"root"`
}

// ─── Ordering ──────────────────────────────────────────────────────────────

type Order struct {
	ID           string                 `json:"id"`
	Name         string                 `json:"name"`
	Description  string                 `json:"description,omitempty"`
	Status       string                 `json:"status"`
	CatalogIDs   []string               `json:"catalog_ids"`
	Pipelines    []PipelineStep         `json:"pipelines"`
	OutputConfig map[string]interface{} `json:"output_config,omitempty"`
	CreatedAt    time.Time              `json:"created_at"`
	UpdatedAt    time.Time              `json:"updated_at"`
	DeliveryURL  string                 `json:"delivery_url,omitempty"`
	Error        string                 `json:"error,omitempty"`
}

type PipelineStep struct {
	Name       string                 `json:"name"`
	Order      int                    `json:"order"`
	Status     string                 `json:"status"`
	Parameters map[string]interface{} `json:"parameters,omitempty"`
}

type CreateOrderRequest struct {
	Name         string                  `json:"name"`
	Description  string                  `json:"description,omitempty"`
	CatalogIDs   []string                `json:"catalog_ids"`
	Pipelines    []CreatePipelineRequest `json:"pipelines"`
	Notification *OrderNotification      `json:"notification,omitempty"`
}

type CreatePipelineRequest struct {
	Name       string                 `json:"name"`
	Parameters map[string]interface{} `json:"parameters,omitempty"`
}

type OrderNotification struct {
	Email      []string `json:"email,omitempty"`
	WebhookURL string   `json:"webhook_url,omitempty"`
}

// ─── Tasking ───────────────────────────────────────────────────────────────

type TaskingRequest struct {
	ID                   string     `json:"id"`
	Name                 string     `json:"name"`
	Description          string     `json:"description,omitempty"`
	Tier                 string     `json:"tier"` // FastView | FlexView
	Status               string     `json:"status"`
	AOI                  *BBox      `json:"aoi"`
	GeometryWKT          string     `json:"geometry_wkt,omitempty"`
	StartDate            time.Time  `json:"start_date"`
	EndDate              time.Time  `json:"end_date"`
	GroundResolutionM    float64    `json:"ground_resolution_m,omitempty"`
	OffNadirMax          float64    `json:"off_nadir_max_deg,omitempty"`
	SunElevationMin      float64    `json:"sun_elevation_min_deg,omitempty"`
	CloudCoverMax        float64    `json:"cloud_cover_max_pct,omitempty"`
	Priority             int        `json:"priority,omitempty"`
	ReferenceID          string     `json:"reference_id,omitempty"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`
	ScheduledAcquisition *time.Time `json:"scheduled_acquisition_at,omitempty"`
	DeliveredAt          *time.Time `json:"delivered_at,omitempty"`
	RejectionReason      string     `json:"rejection_reason,omitempty"`
}

type CreateTaskingRequest struct {
	Name              string             `json:"name"`
	Description       string             `json:"description,omitempty"`
	Tier              string             `json:"tier"`
	AOI               *BBox              `json:"aoi"`
	GeometryWKT       string             `json:"geometry_wkt,omitempty"`
	StartDate         time.Time          `json:"start_date"`
	EndDate           time.Time          `json:"end_date"`
	GroundResolutionM float64            `json:"ground_resolution_m,omitempty"`
	OffNadirMax       float64            `json:"off_nadir_max_deg,omitempty"`
	SunElevationMin   float64            `json:"sun_elevation_min_deg,omitempty"`
	CloudCoverMax     float64            `json:"cloud_cover_max_pct,omitempty"`
	Priority          int                `json:"priority,omitempty"`
	ReferenceID       string             `json:"reference_id,omitempty"`
	Notification      *OrderNotification `json:"notification,omitempty"`
}

// ─── Monitoring (AOI Alerts) ───────────────────────────────────────────────

type MonitoringAOI struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Description      string    `json:"description,omitempty"`
	AOI              *BBox     `json:"aoi"`
	GeometryWKT      string    `json:"geometry_wkt,omitempty"`
	Status           string    `json:"status"`
	SourceCollection string    `json:"source_collection,omitempty"`
	RevisitDays      int       `json:"revisit_days,omitempty"`
	MinResolutionM   float64   `json:"min_resolution_m,omitempty"`
	WebhookURL       string    `json:"webhook_url,omitempty"`
	EmailNotify      []string  `json:"email_notify,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type CreateMonitoringAOI struct {
	Name             string   `json:"name"`
	Description      string   `json:"description,omitempty"`
	AOI              *BBox    `json:"aoi"`
	GeometryWKT      string   `json:"geometry_wkt,omitempty"`
	SourceCollection string   `json:"source_collection,omitempty"`
	RevisitDays      int      `json:"revisit_days,omitempty"`
	MinResolutionM   float64  `json:"min_resolution_m,omitempty"`
	WebhookURL       string   `json:"webhook_url,omitempty"`
	EmailNotify      []string `json:"email_notify,omitempty"`
}

type MonitoringAlert struct {
	ID             string     `json:"id"`
	AOIID          string     `json:"aoi_id"`
	Severity       string     `json:"severity"`
	CatalogID      string     `json:"catalog_id"`
	AcquiredAt     time.Time  `json:"acquired_at"`
	ChangeSummary  string     `json:"change_summary,omitempty"`
	ChangePercent  float64    `json:"change_percent,omitempty"`
	PreviewURL     string     `json:"preview_url,omitempty"`
	GeometryWKT    string     `json:"geometry_wkt,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	Acknowledged   bool       `json:"acknowledged"`
	AcknowledgedAt *time.Time `json:"acknowledged_at,omitempty"`
}

type MonitoringWebhookPayload struct {
	Event     string           `json:"event"`
	Timestamp time.Time        `json:"timestamp"`
	Alert     *MonitoringAlert `json:"alert,omitempty"`
	AOI       *MonitoringAOI   `json:"aoi,omitempty"`
	Order     *Order           `json:"order,omitempty"`
	Tasking   *TaskingRequest  `json:"tasking,omitempty"`
	Signature string           `json:"x-maxar-signature"`
}
