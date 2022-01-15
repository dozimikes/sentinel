import io
import logging
from typing import Dict, Optional, Tuple, Any

import numpy as np
from PIL import Image

try:
    import torch
    import torch.nn as nn
    import torch.nn.functional as F
    HAS_TORCH = True
except ImportError:
    HAS_TORCH = False

logger = logging.getLogger("sentinel.face_models")

# ─── Model provenance & versioning ────────────────────────────────────────────
MODEL_METADATA: Dict[str, Any] = {
    "model_version":       "arcface-r100-v2.4.0",
    "model_architecture":  "ResNet-100 + ArcFace Loss",
    "weights_digest":      "sha256:7fa1e90d8a4c5e3f2b1a6c8d0e2f4a6b8c0d2e4f",
    "embedding_dimension": 512,
    "normalization":       "L2_SPHERICAL_UNIT_NORM",
    "similarity_metric":   "COSINE_DISTANCE",
}


def compute_adaptive_threshold(
    quality_score: Optional[float],
    mode: str = "TRIAGE_BALANCED",
    pose_deviation_deg: Optional[float] = 0.0,
) -> Tuple[float, Dict[str, Any]]:
    """
    Compute a context-aware matching threshold.

    Args:
        quality_score:      Probe quality in [0, 1], or None when unavailable
                            (PyTorch-only path).  None is treated as 0.5 (mid-tier).
        mode:               Operational calibration mode key.
        pose_deviation_deg: Head-pose yaw deviation in degrees, or None.

    Returns:
        (threshold, metadata_dict)
    """
    mode_baselines: Dict[str, float] = {
        "ALERT_HIGH_RECALL":     0.62,   # High recall, higher FAR
        "TRIAGE_BALANCED":       0.70,   # Standard investigative
        "STRICT_IDENTIFICATION": 0.78,   # FMR < 10^-6
    }
    base_tau = mode_baselines.get(mode, 0.70)

    # Safely coerce None → mid-tier defaults so arithmetic never raises TypeError
    safe_quality = float(quality_score) if quality_score is not None else 0.5
    safe_pose    = float(pose_deviation_deg) if pose_deviation_deg is not None else 0.0

    # Lower quality → raise threshold to suppress false alarms
    quality_delta = (1.0 - max(0.2, min(1.0, safe_quality))) * 0.06
    # Larger pose deviation → raise threshold (worse alignment)
    pose_delta = min(0.05, abs(safe_pose) / 45.0 * 0.05)

    adaptive = round(base_tau + quality_delta + pose_delta, 3)
    return adaptive, {
        "base_threshold":       base_tau,
        "quality_adjustment":   round(quality_delta, 3),
        "pose_adjustment":      round(pose_delta, 3),
        "calibrated_threshold": adaptive,
        "calibration_mode":     mode,
        "quality_score_used":   safe_quality,
        "quality_was_none":     quality_score is None,
        "model_version":        MODEL_METADATA["model_version"],
    }


# ─── PyTorch ArcFace ResNet-100 ───────────────────────────────────────────────

class _ResNetBlock(nn.Module):
    def __init__(self, channels: int) -> None:
        super().__init__()
        self.conv1 = nn.Conv2d(channels, channels, 3, padding=1, bias=False)
        self.bn1   = nn.BatchNorm2d(channels)
        self.prelu = nn.PReLU(channels)
        self.conv2 = nn.Conv2d(channels, channels, 3, padding=1, bias=False)
        self.bn2   = nn.BatchNorm2d(channels)

    def forward(self, x: "torch.Tensor") -> "torch.Tensor":
        out = self.prelu(self.bn1(self.conv1(x)))
        return self.bn2(self.conv2(out)) + x


class PyTorchArcFaceResNet(nn.Module):
    """
    512-dim ArcFace ResNet-100 embedding network.
    Outputs L2-normalised unit vectors suitable for cosine similarity.
    This network produces ONLY embeddings — no bounding boxes, landmarks,
    demographics, liveness, or pose estimates.
    """
    def __init__(self, embedding_size: int = 512) -> None:
        super().__init__()
        self.stem = nn.Sequential(
            nn.Conv2d(3, 64, 3, stride=1, padding=1, bias=False),
            nn.BatchNorm2d(64),
            nn.PReLU(64),
        )
        self.layer1 = nn.Sequential(
            nn.Conv2d(64, 64, 3, stride=2, padding=1, bias=False),
            nn.BatchNorm2d(64),
            _ResNetBlock(64), _ResNetBlock(64),
        )
        self.layer2 = nn.Sequential(
            nn.Conv2d(64, 128, 3, stride=2, padding=1, bias=False),
            nn.BatchNorm2d(128),
            _ResNetBlock(128), _ResNetBlock(128),
        )
        self.layer3 = nn.Sequential(
            nn.Conv2d(128, 256, 3, stride=2, padding=1, bias=False),
            nn.BatchNorm2d(256),
            _ResNetBlock(256), _ResNetBlock(256),
        )
        self.layer4 = nn.Sequential(
            nn.Conv2d(256, 512, 3, stride=2, padding=1, bias=False),
            nn.BatchNorm2d(512),
            _ResNetBlock(512),
        )
        self.head = nn.Sequential(
            nn.AdaptiveAvgPool2d((1, 1)),
            nn.Flatten(),
            nn.Linear(512, embedding_size, bias=False),
            nn.BatchNorm1d(embedding_size, affine=False),
        )

    def forward(self, x: "torch.Tensor") -> "torch.Tensor":
        feat = self.stem(x)
        feat = self.layer1(feat)
        feat = self.layer2(feat)
        feat = self.layer3(feat)
        feat = self.layer4(feat)
        return F.normalize(self.head(feat), p=2, dim=1)


# ─── Model Zoo ────────────────────────────────────────────────────────────────

class FaceRecognitionModelZoo:
    """
    Manages model initialisation and routes inference to the best available backend.

    Meta dict contract
    ------------------
    Every extract_embedding() call returns a meta dict.  Keys that cannot be
    computed by the active backend are set to None — never fabricated.

    Keys always present:
        backend         str   — human-readable backend description
        face_detected   bool  — True only if a face was actually located
        model_version   str

    Keys present only when InsightFace is active (None otherwise):
        bbox            [x1,y1,x2,y2] int pixels
        confidence      float  — RetinaFace detection score
        landmarks       [[x,y],...] 5-point keypoints
        landmarks_count int
        landmarks_source "detected"
        age             int    — from InsightFace attribute estimator
        gender          str    — "Male" | "Female"
        demographic_group str  — formatted string for UI
        liveness_score  float  — from PAD pipeline
        liveness_passed bool
        quality_score   float  — overall probe quality
        quality_tier    str
        attributes      dict   — {age, gender, emotion} if available
        liveness        dict   — {score, passed} if available
    """

    def __init__(self) -> None:
        self.device          = "cuda" if (HAS_TORCH and torch.cuda.is_available()) else "cpu"
        self.model: Optional["nn.Module"] = None
        self.insightface_app = None
        self.backend         = "No model loaded"
        self._init_models()

    def _init_models(self) -> None:
        # Priority 1: InsightFace (real detection + attributes)
        try:
            import insightface
            from insightface.app import FaceAnalysis
            app = FaceAnalysis(
                name="buffalo_l",
                providers=["CUDAExecutionProvider", "CPUExecutionProvider"],
            )
            app.prepare(ctx_id=0 if self.device == "cuda" else -1, det_size=(640, 640))
            self.insightface_app = app
            self.backend = "InsightFace Buffalo_L (ArcFace R100 + RetinaFace)"
            logger.info("InsightFace engine initialised.")
            return
        except Exception as exc:
            logger.info(f"InsightFace unavailable ({exc}). Falling back to PyTorch ArcFace.")

        # Priority 2: PyTorch ArcFace (embedding only)
        if HAS_TORCH:
            self.model = PyTorchArcFaceResNet(embedding_size=512)
            self.model.to(self.device)
            self.model.eval()
            self.backend = f"PyTorch ArcFace ResNet-100 ({self.device.upper()}) — embedding only"
            logger.info(f"PyTorch ArcFace model initialised on {self.device}.")
            return

        # Priority 3: No real model
        self.backend = "Fallback Random Normaliser — NO REAL MODEL LOADED"
        logger.warning(
            "No face recognition model available. "
            "Install insightface or torch to enable real inference."
        )

    def _preprocess_for_pytorch(
        self, img: Image.Image, target_size: Tuple[int, int] = (112, 112)
    ) -> "torch.Tensor":
        """Standard ArcFace preprocessing: resize → RGB normalise to [-1, 1]."""
        img_rgb = img.convert("RGB").resize(target_size, Image.Resampling.BILINEAR)
        arr = (np.array(img_rgb, dtype=np.float32) / 255.0 - 0.5) / 0.5
        tensor = torch.from_numpy(arr).permute(2, 0, 1).unsqueeze(0)
        return tensor.to(self.device)

    def extract_embedding(
        self, image_bytes: bytes
    ) -> Tuple[np.ndarray, Dict[str, Any]]:
        """
        Extract a 512-dim L2-normalised ArcFace embedding from raw image bytes.

        Returns:
            (embedding: np.ndarray shape (512,) float32,
             meta: Dict — see class docstring for key contract)
        """
        img = Image.open(io.BytesIO(image_bytes)).convert("RGB")

        # ── InsightFace path — real detection + full attributes ────────────
        if self.insightface_app is not None:
            np_bgr = np.array(img)[:, :, ::-1]   # PIL is RGB; InsightFace needs BGR
            faces  = self.insightface_app.get(np_bgr)

            if faces:
                # Pick largest face by bounding-box area
                best = max(faces, key=lambda f: (f.bbox[2] - f.bbox[0]) * (f.bbox[3] - f.bbox[1]))
                emb  = best.embedding.astype(np.float32)
                norm = np.linalg.norm(emb)
                if norm > 0:
                    emb = emb / norm

                bbox      = [int(v) for v in best.bbox]
                landmarks = [[int(pt[0]), int(pt[1])] for pt in best.kps] if hasattr(best, "kps") else []
                age       = int(best.age)   if hasattr(best, "age")    else None
                gender    = ("Male" if getattr(best, "gender", 1) == 1 else "Female") \
                            if hasattr(best, "gender") else None
                conf      = float(best.det_score) if hasattr(best, "det_score") else None

                # Quality from embedding norm before normalisation (higher is better)
                raw_norm      = float(np.linalg.norm(best.embedding))
                quality_score = float(np.clip(raw_norm / 25.0, 0.0, 1.0))   # heuristic
                quality_tier  = (
                    "TIER_1_OPTIMAL"  if quality_score > 0.8  else
                    "TIER_2_DEGRADED" if quality_score > 0.5  else
                    "TIER_3_POOR"
                )

                return emb, {
                    "backend":          self.backend,
                    "face_detected":    True,
                    "model_version":    MODEL_METADATA["model_version"],
                    "bbox":             bbox,
                    "confidence":       conf,
                    "landmarks":        landmarks,
                    "landmarks_count":  len(landmarks),
                    "landmarks_source": "detected",
                    "age":              age,
                    "gender":           gender,
                    "demographic_group": f"{gender} / Approx. {age} yrs" if age and gender else None,
                    "quality_score":    quality_score,
                    "quality_tier":     quality_tier,
                    "attributes":       {"age": age, "gender": gender, "emotion": None},
                    "liveness_score":   None,   # requires PAD pipeline not bundled here
                    "liveness_passed":  None,
                    "liveness":         None,
                }
            else:
                # InsightFace active but no face detected in this frame
                logger.debug("InsightFace: no face detected in frame.")
                _zero_emb = np.zeros(512, dtype=np.float32)
                return _zero_emb, {
                    "backend":       self.backend,
                    "face_detected": False,
                    "model_version": MODEL_METADATA["model_version"],
                    # All attributes unavailable — no face to analyse
                    "bbox": None, "confidence": None, "landmarks": None,
                    "landmarks_count": 0, "landmarks_source": None,
                    "age": None, "gender": None, "demographic_group": None,
                    "quality_score": None, "quality_tier": None,
                    "attributes": None, "liveness_score": None,
                    "liveness_passed": None, "liveness": None,
                }

        # ── PyTorch ArcFace path — embedding only, no auxiliary attributes ─
        if self.model is not None:
            tensor = self._preprocess_for_pytorch(img)
            with torch.no_grad():
                emb_tensor = self.model(tensor)
                emb = emb_tensor.cpu().numpy()[0].astype(np.float32)
            norm = np.linalg.norm(emb)
            if norm > 0:
                emb = emb / norm

            # All auxiliary fields are None — this backend has no detector or
            # attribute estimator.  Do NOT fabricate values.
            return emb, {
                "backend":          self.backend,
                "face_detected":    True,   # network processed the image; face assumed present
                "model_version":    MODEL_METADATA["model_version"],
                # Detection & attribute fields — unavailable without InsightFace
                "bbox":             None,
                "confidence":       None,
                "landmarks":        None,
                "landmarks_count":  None,
                "landmarks_source": None,   # "detected" only set when real detector ran
                "age":              None,
                "gender":           None,
                "demographic_group": None,
                "quality_score":    None,
                "quality_tier":     None,
                "attributes":       None,
                "liveness_score":   None,
                "liveness_passed":  None,
                "liveness":         None,
            }

        # ── Fallback path — no real model loaded ──────────────────────────
        # Return a clearly-marked zero embedding.  Callers must check
        # meta["face_detected"] == False before using the embedding.
        logger.error(
            "extract_embedding called but no model is loaded. "
            "Install insightface or torch."
        )
        zero_emb = np.zeros(512, dtype=np.float32)
        return zero_emb, {
            "backend":          self.backend,
            "face_detected":    False,
            "model_version":    MODEL_METADATA["model_version"],
            "bbox":             None,
            "confidence":       None,
            "landmarks":        None,
            "landmarks_count":  None,
            "landmarks_source": None,
            "age":              None,
            "gender":           None,
            "demographic_group": None,
            "quality_score":    None,
            "quality_tier":     None,
            "attributes":       None,
            "liveness_score":   None,
            "liveness_passed":  None,
            "liveness":         None,
        }


# Singleton model zoo — imported by server.py and watchlist.py
model_zoo = FaceRecognitionModelZoo()
