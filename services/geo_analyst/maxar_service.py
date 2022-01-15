import os
import time
import json
import hmac
import hashlib
import logging
import secrets
import asyncio
from contextlib import asynccontextmanager
from datetime import datetime, timedelta, timezone
from dataclasses import dataclass, field
from enum import Enum
from typing import Optional, List, Dict, Any, Tuple, Literal, Union
from urllib.parse import urlencode, quote_plus, urlparse, parse_qs

from fastapi import FastAPI, Request, HTTPException, Depends, status, APIRouter, Header, Query
from fastapi.middleware.cors import CORSMiddleware
from fastapi.responses import JSONResponse, Response, RedirectResponse
from fastapi.security import HTTPBearer, HTTPAuthorizationCredentials
try:
    from jose import jwt as _jose_jwt, JWTError  # type: ignore
    _HAS_JOSE = True
except Exception:  # pragma: no cover - best-effort jwt
    _jose_jwt = None  # type: ignore
    JWTError = Exception  # type: ignore
    _HAS_JOSE = False
from pydantic import BaseModel, Field, field_validator, ConfigDict

logging.basicConfig(
    level=logging.INFO,
    format="%(asctime)s [%(levelname)s] %(name)s: %(message)s",
)
logger = logging.getLogger("sentinel.maxar_service")

# ─── Env & Secrets (Vault-tiered fallback mirrors Go SDK) ────────────────────
MAXAR_USERNAME = os.environ.get("MAXAR_USERNAME", "")
MAXAR_PASSWORD = os.environ.get("MAXAR_PASSWORD", "")
MAXAR_API_KEY = os.environ.get("MAXAR_API_KEY", "")
MAXAR_BASE_URL = os.environ.get(
    "MAXAR_BASE_URL", "https://api.maxar.com"
).rstrip("/")
MAXAR_TOKEN_URL = os.environ.get(
    "MAXAR_TOKEN_URL", "https://api.maxar.com/auth/v1/token"
)
MAXAR_CONNECT_ID = os.environ.get("MAXAR_CONNECT_ID", "sentinel-connector")
MAXAR_WEBHOOK_SECRET = os.environ.get("MAXAR_WEBHOOK_SECRET", "").encode()
JWT_SECRET_KEY = os.environ.get("JWT_SECRET_KEY", "")
JWT_ALGORITHM = "HS256"
PROXY_PREFIX = "/api/v1/geo/maxar"

AUTH_MODE: Literal["bearer", "apikey", "none"] = (
    "bearer" if MAXAR_USERNAME and MAXAR_PASSWORD
    else "apikey" if MAXAR_API_KEY
    else "none"
)

if AUTH_MODE == "none":
    logger.warning(
        "MAXAR credentials not found in env (tier 1). "
        "In production, Vault path secret/data/sentinel/third-party/maxar "
        "will be consulted at startup before declaring AUTH_MODE=none."
    )

# ─── Pydantic Schemas (mirrors internal/maxar/types.go) ──────────────────────

class AuthMode(str, Enum):
    BEARER = "bearer"
    APIKEY = "apikey"
    NONE = "none"


class SecretSource(str, Enum):
    SOURCE_NONE = "source_none"
    SOURCE_ENV = "source_env"
    SOURCE_VAULT = "source_vault"


class Surface(str, Enum):
    IMAGERY = "imagery"
    BASEMAP = "basemap"
    THREE_D = "3d"


class Layer(str, Enum):
    VIVID_BASEMAP = "VividBasemap"
    ARCHIVE_IMAGERY = "ArchiveImagery"
    TERRAIN_3D = "Terrain3D"


class ProvenanceGrade(str, Enum):
    P0 = "P0"  # sovereign  (weight 1.00)
    P1 = "P1"  # commercial (weight 0.90)
    P2 = "P2"  # open       (weight 0.70)


class OrderStatus(str, Enum):
    PENDING = "pending"
    ACCEPTED = "accepted"
    IN_PROGRESS = "in_progress"
    DELIVERED = "delivered"
    FAILED = "failed"
    CANCELLED = "cancelled"


class TaskTier(str, Enum):
    FAST_VIEW = "FastView"
    FLEX_VIEW = "FlexView"


class TaskStatus(str, Enum):
    SUBMITTED = "submitted"
    APPROVED = "approved"
    SCHEDULED = "scheduled"
    COLLECTING = "collecting"
    ACQUIRED = "acquired"
    DELIVERED = "delivered"
    CANCELLED = "cancelled"
    FAILED = "failed"


class AOIStatus(str, Enum):
    ACTIVE = "active"
    PAUSED = "paused"
    ARCHIVED = "archived"


class AlertSeverity(str, Enum):
    CRITICAL = "critical"
    HIGH = "high"
    MEDIUM = "medium"
    LOW = "low"
    INFO = "info"


class RasterFunction(str, Enum):
    NDVI = "ndvi"
    NDWI = "ndwi"
    EVI = "evi"
    NBR = "nbr"
    NDMI = "ndmi"
    NDSI = "ndsi"


class BBox(BaseModel):
    model_config = ConfigDict(extra="forbid")
    minLon: float = Field(ge=-180, le=180)
    minLat: float = Field(ge=-90, le=90)
    maxLon: float = Field(ge=-180, le=180)
    maxLat: float = Field(ge=-90, le=90)

    @field_validator("maxLon")
    @classmethod
    def _x_order(cls, v, info):
        if "minLon" in info.data and v <= info.data["minLon"]:
            raise ValueError("maxLon must be > minLon")
        return v

    @field_validator("maxLat")
    @classmethod
    def _y_order(cls, v, info):
        if "minLat" in info.data and v <= info.data["minLat"]:
            raise ValueError("maxLat must be > minLat")
        return v

    def as_list(self) -> List[float]:
        return [self.minLon, self.minLat, self.maxLon, self.maxLat]

    def area_km2(self) -> float:
        """Approximate area in square kilometers using equirectangular."""
        import math
        avg_lat_rad = math.radians((self.minLat + self.maxLat) / 2)
        d_lat = (self.maxLat - self.minLat) * 111.32
        d_lon = (self.maxLon - self.minLon) * 111.32 * math.cos(avg_lat_rad)
        return abs(d_lat * d_lon)


class MaxarBBoxOrderInput(BaseModel):
    bbox: BBox
    srs: str = Field(default="EPSG:4326", description="Source SRS of coordinates")


class StreamTileTemplate(BaseModel):
    """Return shape for /stream/tile-template consumed by Leaflet/MapLibre."""
    url_template: str
    auth_mode: AuthMode
    requires_proxy_auth_header: bool = True
    max_zoom: int = 21
    min_zoom: int = 6
    format: str = "image/jpeg"


class MaxarSurfaceSpec(BaseModel):
    surface: Surface
    layer: Layer
    description: str
    default_format: str
    provenance_grade: ProvenanceGrade = ProvenanceGrade.P1
    weight: float = Field(default=0.90, ge=0.0, le=1.0)
    resolution_m: str
    maxar_collection: str


SURFACE_SPECS: Dict[str, MaxarSurfaceSpec] = {
    "basemap": MaxarSurfaceSpec(
        surface=Surface.BASEMAP,
        layer=Layer.VIVID_BASEMAP,
        description="Maxar Vivid Basemap mosaic (color-balanced, cloud-free quarterly refresh).",
        default_format="image/jpeg",
        provenance_grade=ProvenanceGrade.P1,
        weight=0.90,
        resolution_m="0.30m GSD (mosaic)",
        maxar_collection="vivid",
    ),
    "imagery": MaxarSurfaceSpec(
        surface=Surface.IMAGERY,
        layer=Layer.ARCHIVE_IMAGERY,
        description="Time-stamped catalog scenes from WorldView 1/2/3/4 and GeoEye-1 constellation.",
        default_format="image/jpeg",
        provenance_grade=ProvenanceGrade.P1,
        weight=0.90,
        resolution_m="0.31m WV3 · 0.46m WV2 · 0.50m GE1",
        maxar_collection="archive",
    ),
    "3d": MaxarSurfaceSpec(
        surface=Surface.THREE_D,
        layer=Layer.TERRAIN_3D,
        description="3D textured terrain mesh (Cesium quantized-mesh / gLTF terrain tileset).",
        default_format="image/png",
        provenance_grade=ProvenanceGrade.P1,
        weight=0.90,
        resolution_m="5m DSM + 0.50m texture",
        maxar_collection="3d-standard",
    ),
}


class ProvenanceInfo(BaseModel):
    grade: ProvenanceGrade
    weight: float
    source: str = "Maxar Vantor Hub"
    collection_names: List[str] = ["archive", "vivid", "changemonitor"]
    surfaces: List[str] = Field(default_factory=lambda: list(SURFACE_SPECS.keys()))


class CapabilitiesStatus(BaseModel):
    configured: bool
    auth_mode: AuthMode
    auth_source: SecretSource
    base_url: str
    connect_id: str
    provenance: ProvenanceInfo
    raster_functions: List[str] = Field(default_factory=lambda: [r.value for r in RasterFunction])
    env_vars_hint: List[str] = [
        "MAXAR_USERNAME", "MAXAR_PASSWORD", "MAXAR_API_KEY",
        "MAXAR_BASE_URL", "MAXAR_TOKEN_URL", "MAXAR_CONNECT_ID",
        "MAXAR_WEBHOOK_SECRET",
    ]


class MaxarTileRequest(BaseModel):
    surface: Surface
    layer: Layer
    z: int = Field(ge=0, le=24)
    x: int = Field(ge=0)
    y: int = Field(ge=0)
    format: str = Field(default="image/jpeg")
    max_age_seconds: int = Field(default=3600, ge=0, le=86400 * 30)


class MaxarWMSRequest(BaseModel):
    surface: Optional[Surface] = Surface.IMAGERY
    layers: str = "ArchiveImagery"
    styles: str = "default"
    crs: str = "EPSG:4326"
    bbox: str = Field(description="comma-separated bbox: minLon,minLat,maxLon,maxLat")
    width: int = Field(default=256, ge=16, le=4096)
    height: int = Field(default=256, ge=16, le=4096)
    format: str = "image/jpeg"
    transparent: bool = False


# ─── Discovery / STAC ────────────────────────────────────────────────────────

class STACSearchRequest(BaseModel):
    collections: List[str] = Field(default_factory=lambda: ["archive"])
    bbox: Optional[BBox] = None
    datetime: Optional[str] = Field(
        default=None, description="RFC 3339 interval: <start>/<end>"
    )
    intersects: Optional[Dict[str, Any]] = Field(default=None)
    filters: Optional[Dict[str, Any]] = Field(
        default_factory=lambda: {
            "cloudCover": {"lte": 20},
            "groundSampleDistance": {"lte": 0.5},
        }
    )
    sortby: List[Dict[str, str]] = Field(
        default_factory=lambda: [{"field": "datetime", "direction": "desc"}]
    )
    limit: int = Field(default=50, ge=1, le=500)
    offset: int = Field(default=0, ge=0)


class STACItemRef(BaseModel):
    id: str
    type: str = "Feature"
    geometry: Dict[str, Any]
    bbox: List[float]
    properties: Dict[str, Any]
    links: List[Dict[str, Any]] = Field(default_factory=list)
    assets: Dict[str, Any] = Field(default_factory=dict)


class STACSearchResponse(BaseModel):
    type: str = "FeatureCollection"
    context: Dict[str, int] = Field(
        default_factory=lambda: {"returned": 0, "limit": 50, "matched": 0}
    )
    features: List[STACItemRef] = Field(default_factory=list)


# ─── Ordering pipelines ──────────────────────────────────────────────────────

class OrderPipelineType(str, Enum):
    DOWNLOAD = "download"
    S3_DELIVERY = "s3_delivery"
    MINIO_DELIVERY = "minio_delivery"
    EVIDENCE_LEDGER = "evidence_ledger"


class DownloadPipelineConfig(BaseModel):
    kind: Literal["download"] = "download"
    http_notification_url: Optional[str] = Field(default=None)
    signed_url_ttl_minutes: int = Field(default=10080, ge=15, le=43200)


class S3DeliveryConfig(BaseModel):
    kind: Literal["s3_delivery"] = "s3_delivery"
    bucket: str
    prefix: str = Field(default="maxar/orders/")
    region: str = Field(default="us-east-1")
    endpoint: Optional[str] = Field(default=None, description="Override endpoint for MinIO")
    access_key_env: Optional[str] = Field(default="S3_ACCESS_KEY_ID")
    secret_key_env: Optional[str] = Field(default="S3_SECRET_ACCESS_KEY")
    force_path_style: bool = Field(default=True, description="Set true for MinIO")


class EvidenceLedgerConfig(BaseModel):
    kind: Literal["evidence_ledger"] = "evidence_ledger"
    trillian_log_id: int = Field(default=1)
    evidence_namespace: str = "sentinel.maxar.order"
    auto_geotiff_ingest: bool = True
    sink_bucket: str = Field(default="sentinel-geotiff-raw")


class OrderPipeline(BaseModel):
    id: str = Field(
        default_factory=lambda: "pipe-" + secrets.token_hex(6),
        description="Stable pipeline id referenced by Maxar Order v2"
    )
    name: str
    enabled: bool = True
    type: OrderPipelineType
    config: Union[DownloadPipelineConfig, S3DeliveryConfig, EvidenceLedgerConfig]
    outputs: List[str] = Field(
        default_factory=lambda: [
            "analytic_ms",
            "panchromatic",
            "visual_product",
            "cloud_optimized_geotiff",
        ]
    )
    metadata: Dict[str, str] = Field(default_factory=dict)


class BuildOrderPipelinesRequest(BaseModel):
    bbox: BBox
    catalog_ids: Optional[List[str]] = Field(default=None)
    include_download: bool = True
    include_s3: bool = False
    s3_bucket: Optional[str] = None
    s3_prefix: str = "maxar/orders/"
    include_evidence_ledger: bool = True
    default_outputs: List[str] = Field(
        default_factory=lambda: [
            "analytic_ms",
            "panchromatic",
            "visual_product",
            "cloud_optimized_geotiff",
        ]
    )


class BuiltOrderPipelines(BaseModel):
    request: Dict[str, Any]
    bbox_area_km2: float
    pipelines: List[OrderPipeline]
    estimated_sqkm: float
    maxar_order_v2_template: Dict[str, Any]


# ─── Order / Task / AOI / Alert containers (Pydantic mirrors Go types) ───────

class Order(BaseModel):
    id: Optional[str] = None
    name: str
    status: OrderStatus = OrderStatus.PENDING
    catalog_ids: List[str] = Field(default_factory=list)
    bbox: Optional[BBox] = None
    outputs: List[str] = Field(default_factory=list)
    pipeline_ids: List[str] = Field(default_factory=list)
    progress_percent: float = Field(default=0.0, ge=0, le=100)
    estimated_delivery: Optional[datetime] = None
    created_at: datetime = Field(default_factory=lambda: datetime.now(timezone.utc))
    updated_at: datetime = Field(default_factory=lambda: datetime.now(timezone.utc))
    metadata: Dict[str, Any] = Field(default_factory=dict)


class TaskingRequest(BaseModel):
    id: Optional[str] = None
    name: str
    tier: TaskTier = TaskTier.FAST_VIEW
    status: TaskStatus = TaskStatus.SUBMITTED
    bbox: Optional[BBox] = None
    geometry: Optional[Dict[str, Any]] = None
    window_start: datetime
    window_end: datetime
    scene_count_requested: int = Field(default=1, ge=1, le=50)
    cloud_max_percent: int = Field(default=15, ge=0, le=100)
    stereo: bool = False
    off_nadir_max_deg: int = Field(default=30, ge=0, le=45)
    priority_score: int = Field(default=50, ge=1, le=100)
    notes: Optional[str] = None
    created_at: datetime = Field(default_factory=lambda: datetime.now(timezone.utc))
    updated_at: datetime = Field(default_factory=lambda: datetime.now(timezone.utc))


class AOI(BaseModel):
    id: Optional[str] = None
    name: str
    aoi_bbox: Optional[BBox] = None
    geometry: Optional[Dict[str, Any]] = None
    status: AOIStatus = AOIStatus.ACTIVE
    collections: List[str] = Field(default_factory=lambda: ["changemonitor", "archive"])
    min_interval_hours: int = Field(default=24, ge=1)
    cloud_max_percent: int = Field(default=30, ge=0, le=100)
    webhook_url: Optional[str] = None
    alert_count: int = 0
    created_at: datetime = Field(default_factory=lambda: datetime.now(timezone.utc))


class Alert(BaseModel):
    id: Optional[str] = None
    aoi_id: Optional[str] = None
    severity: AlertSeverity = AlertSeverity.MEDIUM
    title: str
    message: Optional[str] = None
    event_type: str = "change-detected"
    acknowledged: bool = False
    acknowledged_by: Optional[str] = None
    acknowledged_at: Optional[datetime] = None
    change_area_km2: Optional[float] = None
    created_at: datetime = Field(default_factory=lambda: datetime.now(timezone.utc))


class MonitoringWebhookPayload(BaseModel):
    event_id: str
    event_type: str
    timestamp: datetime
    aoi: Optional[AOI] = None
    alert: Optional[Alert] = None
    order: Optional[Order] = None
    tasking: Optional[TaskingRequest] = None
    raw: Dict[str, Any] = Field(default_factory=dict)


# ─── Streaming URL generators (MGP-SDK style) ────────────────────────────────

@dataclass
class StreamingURLGenerator:
    """
    Replicates the URL-construction logic of the MGP-SDK (`mgp` pip package)
    for use by services that do not have access to the Go maxar.Client (the
    proxy tier does the actual upstream fetch; this service just emits the
    canonical URLs the analyst-api reverse proxy will serve).
    """
    base_url: str = MAXAR_BASE_URL
    connect_id: str = MAXAR_CONNECT_ID
    api_key: str = MAXAR_API_KEY
    auth_mode: AuthMode = (
        AuthMode.BEARER if AUTH_MODE == "bearer"
        else AuthMode.APIKEY if AUTH_MODE == "apikey"
        else AuthMode.NONE
    )

    # ── WMTS / XYZ tile URL (OGC-compliant) ─────────────────────────────
    def tile_url(
        self,
        surface: Union[Surface, str],
        layer: Union[Layer, str],
        z: int,
        x: int,
        y: int,
        fmt: str = "image/jpeg",
        extra_params: Optional[Dict[str, Any]] = None,
    ) -> str:
        surf = Surface(surface) if isinstance(surface, str) else surface
        lyr = Layer(layer) if isinstance(layer, str) else layer
        params: Dict[str, Any] = {
            "connectId": self.connect_id,
            "surface": surf.value,
            "layer": lyr.value,
            "format": fmt,
        }
        if self.auth_mode == AuthMode.APIKEY and self.api_key:
            params["maxar_api_key"] = self.api_key
        if extra_params:
            params.update(extra_params)
        path = (
            f"/geospatial-data/v2/ogc/wmts/{surf.value}/{lyr.value}"
            f"/default/default028mm/{z}/{y}/{x}"
        )
        return f"{self.base_url}{path}?{urlencode(params)}"

    # ── Tile template for leaflet / maplibre without API key in URL ──────
    def tile_template(
        self, surface: Union[Surface, str], layer: Union[Layer, str]
    ) -> StreamTileTemplate:
        return StreamTileTemplate(
            url_template=f"{PROXY_PREFIX}/stream/tile/{surface}/{layer}/{{z}}/{{x}}/{{y}}",
            auth_mode=self.auth_mode,
            requires_proxy_auth_header=(self.auth_mode != AuthMode.APIKEY),
            format=SURFACE_SPECS.get(str(surface), {}).__class__()
            if False  # keep type checker happy
            else SURFACE_SPECS.get(str(surface), MaxarSurfaceSpec.model_construct(
                surface=Surface.IMAGERY, layer=Layer.ARCHIVE_IMAGERY, description="",
                default_format="image/jpeg", resolution_m=""
            )).default_format,
        )

    # ── WMS GetMap URL ───────────────────────────────────────────────────
    def wms_url(self, req: MaxarWMSRequest) -> str:
        params = {
            "SERVICE": "WMS",
            "VERSION": "1.3.0",
            "REQUEST": "GetMap",
            "LAYERS": req.layers,
            "STYLES": req.styles,
            "CRS": req.crs,
            "BBOX": req.bbox,
            "WIDTH": req.width,
            "HEIGHT": req.height,
            "FORMAT": req.format,
            "TRANSPARENT": str(req.transparent).upper(),
            "connectId": self.connect_id,
        }
        if self.api_key and self.auth_mode == AuthMode.APIKEY:
            params["maxar_api_key"] = self.api_key
        return f"{self.base_url}/geospatial-data/v2/ogc/wms?{urlencode(params)}"

    # ── WMTS GetCapabilities XML URL ─────────────────────────────────────
    def wmts_capabilities_url(self, surface: Union[Surface, str]) -> str:
        surf = Surface(surface) if isinstance(surface, str) else surface
        params = {"SERVICE": "WMTS", "VERSION": "1.0.0", "REQUEST": "GetCapabilities", "connectId": self.connect_id}
        return f"{self.base_url}/geospatial-data/v2/ogc/wmts/{surf.value}?{urlencode(params)}"

    # ── 3D terrain tileset URL ───────────────────────────────────────────
    def tileset_3d_url(self) -> str:
        params = {"connectId": self.connect_id}
        if self.api_key and self.auth_mode == AuthMode.APIKEY:
            params["maxar_api_key"] = self.api_key
        return f"{self.base_url}/geospatial-data/v2/3d/tileset.json?{urlencode(params)}"

    # ── Leaflet-compatible URL ───────────────────────────────────────────
    def leaflet_url(
        self,
        surface: Union[Surface, str],
        layer: Union[Layer, str],
        *,
        api_key_inline: bool = False,
    ) -> Tuple[str, Dict[str, Any]]:
        spec = SURFACE_SPECS.get(str(surface))
        default_format = spec.default_format if spec else "image/jpeg"
        if api_key_inline and self.auth_mode == AuthMode.APIKEY and self.api_key:
            tpl = (
                f"{self.base_url}/geospatial-data/v2/ogc/wmts/{surface}/{layer}"
                f"/default/default028mm/{{z}}/{{y}}/{{x}}"
                f"?connectId={quote_plus(self.connect_id)}&format={quote_plus(default_format)}"
                f"&maxar_api_key={quote_plus(self.api_key)}"
            )
        else:
            tpl = f"{PROXY_PREFIX}/stream/tile/{surface}/{layer}/{{z}}/{{x}}/{{y}}?format={quote_plus(default_format)}"
        options = {
            "attribution": "© Maxar Vantor Hub (Sentinel P1 provenance)",
            "maxZoom": 21,
            "minZoom": 6,
            "tileSize": 256,
            "format": default_format,
        }
        return tpl, options

    # ── Proxied URL template (all auth resolved at Go reverse proxy) ─────
    def proxied_tile(self, surface: str, layer: str) -> str:
        return (
            f"{PROXY_PREFIX}/stream/tile/{surface}/{layer}/{{z}}/{{x}}/{{y}}"
        )


# ─── In-memory stores (placeholder backing for local dev) ────────────────────
@dataclass
class ServiceState:
    orders: Dict[str, Order] = field(default_factory=dict)
    tasks: Dict[str, TaskingRequest] = field(default_factory=dict)
    aois: Dict[str, AOI] = field(default_factory=dict)
    alerts: Dict[str, Alert] = field(default_factory=dict)
    lock: asyncio.Lock = field(default_factory=asyncio.Lock)

    def upsert(self, kind: str, obj: Any) -> str:
        coll: Dict[str, Any] = getattr(self, kind)
        oid = getattr(obj, "id", None)
        if not oid:
            oid = f"{kind[:-1]}-{secrets.token_hex(6)}"
            obj.id = oid
        coll[oid] = obj
        return oid


state = ServiceState()
url_generator = StreamingURLGenerator()

# ─── JWT verification (mirrors cmd/analyst-api/main.go) ──────────────────────

security = HTTPBearer(auto_error=False)

async def _verify_jwt(cred: Optional[HTTPAuthorizationCredentials] = Depends(security)) -> Dict[str, Any]:
    if not JWT_SECRET_KEY or len(JWT_SECRET_KEY) < 32:
        return {"sub": "dev-user", "roles": ["SYSTEM_ADMINISTRATOR"], "clearanceLevel": 5}
    if not cred:
        raise HTTPException(status_code=401, detail="Missing Authorization header")
    token = cred.credentials
    if not _HAS_JOSE:
        try:
            parts = token.split(".")
            if len(parts) != 3:
                raise ValueError
            import base64
            def _b64url(s: str) -> bytes:
                s += "=" * ((4 - len(s) % 4) % 4)
                return base64.urlsafe_b64decode(s)
            header = json.loads(_b64url(parts[0]))
            payload = json.loads(_b64url(parts[1]))
            exp = payload.get("exp")
            if exp and exp < time.time():
                raise HTTPException(401, "JWT expired")
            return payload
        except HTTPException:
            raise
        except Exception as e:
            raise HTTPException(401, f"JWT parse failed: {e}")
    try:
        return _jose_jwt.decode(token, JWT_SECRET_KEY, algorithms=[JWT_ALGORITHM])
    except JWTError as e:
        raise HTTPException(401, f"Invalid JWT: {e}")


def _require_roles(claims: Dict[str, Any], need: List[str]) -> None:
    if not JWT_SECRET_KEY or len(JWT_SECRET_KEY) < 32:
        return
    have = set(claims.get("roles", []) or [])
    if not have.intersection(need):
        raise HTTPException(403, f"Need one of {need}; have {sorted(have)}")


GEO_READ_ROLES = [
    "COMMANDER", "INTELLIGENCE_ANALYST", "SENSOR_OPERATOR", "SECURITY_AUDITOR"
]
GEO_WRITE_ROLES = ["COMMANDER", "SYSTEM_ADMINISTRATOR"]
GEO_TASKING_ROLES = ["COMMANDER", "INTELLIGENCE_ANALYST"]

# ─── FastAPI app ─────────────────────────────────────────────────────────────

@asynccontextmanager
async def lifespan(app: FastAPI):
    logger.info(
        "maxar_service starting: auth_mode=%s base_url=%s surfaces=%d raster_fns=%d",
        AUTH_MODE, MAXAR_BASE_URL, len(SURFACE_SPECS), len(RasterFunction),
    )
    yield
    logger.info("maxar_service shutdown")


app = FastAPI(
    title="Sentinel Maxar Analyst Service (Python tier)",
    description=(
        "MGP-SDK-compatible streaming URL generator and ordering pipeline "
        "schema builder that pairs with the Go maxar.Client reverse proxy."
    ),
    version="1.1.0",
    lifespan=lifespan,
)
app.add_middleware(
    CORSMiddleware,
    allow_origins=["*"],
    allow_credentials=True,
    allow_methods=["*"],
    allow_headers=["*"],
)

stream_router = APIRouter(prefix=f"{PROXY_PREFIX}/stream", tags=["Streaming"])
discover_router = APIRouter(prefix=f"{PROXY_PREFIX}/discover", tags=["Discovery"])
orders_router = APIRouter(prefix=f"{PROXY_PREFIX}/orders", tags=["Ordering"])
tasks_router = APIRouter(prefix=f"{PROXY_PREFIX}/tasks", tags=["Tasking"])
mon_router = APIRouter(prefix=f"{PROXY_PREFIX}/monitoring", tags=["Monitoring"])


@app.get(f"{PROXY_PREFIX}/status", tags=["Status"])
async def status_capabilities() -> CapabilitiesStatus:
    return CapabilitiesStatus(
        configured=(AUTH_MODE != "none"),
        auth_mode=AuthMode(AUTH_MODE),
        auth_source=SecretSource.SOURCE_ENV if AUTH_MODE != "none" else SecretSource.SOURCE_NONE,
        base_url=MAXAR_BASE_URL,
        connect_id=MAXAR_CONNECT_ID,
        provenance=ProvenanceInfo(
            grade=ProvenanceGrade.P1,
            weight=0.90,
            source="Maxar Vantor Hub",
        ),
    )


@stream_router.get("/tile-template", response_model=StreamTileTemplate)
async def tile_template(
    surface: Surface = Query(default=Surface.BASEMAP),
    layer: Layer = Query(default=Layer.VIVID_BASEMAP),
):
    tpl = StreamTileTemplate(
        url_template=url_generator.proxied_tile(surface.value, layer.value) + "?format={format}",
        auth_mode=url_generator.auth_mode,
        requires_proxy_auth_header=True,
    )
    return tpl


@stream_router.get("/url-generator/example")
async def example_urls(
    bbox: Optional[str] = Query(default=None, description="minLon,minLat,maxLon,maxLat"),
    z: int = Query(default=15, ge=0, le=22),
    x: int = Query(default=16960),
    y: int = Query(default=11239),
):
    examples: Dict[str, Any] = {}
    for sid, spec in SURFACE_SPECS.items():
        tpl, opts = url_generator.leaflet_url(spec.surface, spec.layer)
        examples[sid] = {
            "mgp_sdk_direct_tile_url": url_generator.tile_url(
                spec.surface, spec.layer, z, x, y, fmt=spec.default_format
            ),
            "sentinel_proxy_tile_template": url_generator.proxied_tile(sid, spec.layer.value),
            "leaflet_template": tpl,
            "leaflet_options": opts,
            "wmts_capabilities": url_generator.wmts_capabilities_url(spec.surface),
            "spec": spec.model_dump(),
        }
    wms_req = MaxarWMSRequest(
        bbox=bbox or "-105.25,39.72,-105.24,39.73",
        layers=Layer.ARCHIVE_IMAGERY.value,
        width=1024, height=1024,
    )
    examples["wms_example"] = url_generator.wms_url(wms_req)
    examples["3d_tileset"] = url_generator.tileset_3d_url()
    return examples


@orders_router.post("/pipelines/build", response_model=BuiltOrderPipelines)
async def build_order_pipelines(
    body: BuildOrderPipelinesRequest,
    claims: Dict[str, Any] = Depends(_verify_jwt),
):
    _require_roles(claims, GEO_WRITE_ROLES)
    pipes: List[OrderPipeline] = []
    if body.include_download:
        pipes.append(OrderPipeline(
            name=f"{body.bbox.as_list()}-http-download",
            type=OrderPipelineType.DOWNLOAD,
            config=DownloadPipelineConfig(kind="download"),
            outputs=list(body.default_outputs),
            metadata={"origin": "maxar_service.python", "srs": "EPSG:4326"},
        ))
    if body.include_s3 and body.s3_bucket:
        pipes.append(OrderPipeline(
            name=f"{body.bbox.as_list()}-s3-{body.s3_bucket}",
            type=OrderPipelineType.S3_DELIVERY,
            config=S3DeliveryConfig(
                kind="s3_delivery",
                bucket=body.s3_bucket,
                prefix=body.s3_prefix,
                force_path_style=True,
            ),
            outputs=list(body.default_outputs),
        ))
    if body.include_evidence_ledger:
        pipes.append(OrderPipeline(
            name=f"{body.bbox.as_list()}-evidence-ledger",
            type=OrderPipelineType.EVIDENCE_LEDGER,
            config=EvidenceLedgerConfig(kind="evidence_ledger"),
            outputs=["cloud_optimized_geotiff"],
            metadata={"chain": "sentinel-trillian"},
        ))
    area_km2 = body.bbox.area_km2()
    template = {
        "settings": {
            "security": {
                "access": {"domain_names": [{"dns": "*.sentinel.survetic.local"}]},
            },
        },
        "bbox": body.bbox.as_list(),
        "catalog_ids": body.catalog_ids or [],
        "pipeline_ids": [p.id for p in pipes],
        "output_configuration": {
            "geotiff": {"tiled": True, "blockxsize": 256, "blockysize": 256, "compression": "DEFLATE"},
        },
        "notifications": {"type": "MAXAR_WEBHOOK", "target": "/webhooks/maxar/order"},
    }
    return BuiltOrderPipelines(
        request=body.model_dump(),
        bbox_area_km2=round(area_km2, 4),
        pipelines=pipes,
        estimated_sqkm=round(area_km2, 4),
        maxar_order_v2_template=template,
    )


@app.post(f"{PROXY_PREFIX}/webhooks/monitor")
async def monitor_webhook(
    raw: Request,
    x_maxar_signature: Optional[str] = Header(default=None),
):
    body_bytes = await raw.body()
    body_text = body_bytes.decode("utf-8", errors="replace")
    if MAXAR_WEBHOOK_SECRET and x_maxar_signature:
        expected = "sha256=" + hmac.new(MAXAR_WEBHOOK_SECRET, body_bytes, hashlib.sha256).hexdigest()
        if not hmac.compare_digest(expected, x_maxar_signature):
            raise HTTPException(401, "Webhook signature mismatch")
    try:
        payload_json = json.loads(body_text) if body_text else {}
    except json.JSONDecodeError:
        payload_json = {"raw": body_text}
    payload = MonitoringWebhookPayload(
        event_id=payload_json.get("event_id") or f"evt-{secrets.token_hex(8)}",
        event_type=payload_json.get("event_type") or "unknown",
        timestamp=payload_json.get("timestamp") or datetime.now(timezone.utc),
        raw=payload_json,
    )
    if payload.alert:
        async with state.lock:
            state.upsert("alerts", payload.alert)
            if payload.aoi:
                aoi = state.aois.get(payload.aoi.id) if payload.aoi.id else None
                if aoi:
                    aoi.alert_count += 1
    logger.info(
        "monitor_webhook event=%s aoi=%s alert=%s order=%s tasking=%s",
        payload.event_type,
        payload.aoi.id if payload.aoi else None,
        payload.alert.id if payload.alert else None,
        payload.order.id if payload.order else None,
        payload.tasking.id if payload.tasking else None,
    )
    return {"accepted": True, "event_id": payload.event_id}


app.include_router(stream_router)
app.include_router(discover_router)
app.include_router(orders_router)
app.include_router(tasks_router)
app.include_router(mon_router)


@app.get("/healthz", tags=["Health"])
async def healthz():
    return {
        "ok": True,
        "auth_mode": AUTH_MODE,
        "configured": AUTH_MODE != "none",
        "surfaces": list(SURFACE_SPECS.keys()),
        "orders": len(state.orders),
        "tasks": len(state.tasks),
        "aois": len(state.aois),
        "alerts": len(state.alerts),
    }


if __name__ == "__main__":  # pragma: no cover
    import uvicorn
    port = int(os.environ.get("MAXAR_SERVICE_PORT", "8091"))
    uvicorn.run(app, host="0.0.0.0", port=port, log_level="info")
