FROM python:3.10-slim-bullseye

ENV PYTHONUNBUFFERED=1 \
    PYTHONDONTWRITEBYTECODE=1 \
    PIP_NO_CACHE_DIR=1

WORKDIR /opt/analytics

# System dependencies for PyTorch, OpenCV headless & IPC
RUN apt-get update && apt-get install -y --no-install-recommends \
    libglib2.0-0 \
    libgomp1 \
    curl \
    && rm -rf /var/lib/apt/lists/*

COPY requirements.txt .
RUN pip install --upgrade pip && pip install -r requirements.txt

# Pre-cache YOLOv8 nano model into container layer
RUN python -c "from ultralytics import YOLO; YOLO('yolov8n.pt')"

COPY . .

RUN useradd -m -u 1000 appuser && \
    mkdir -p /tmp/sentinel_ipc && \
    chown -R appuser:appuser /opt/analytics /tmp/sentinel_ipc

USER appuser

ENTRYPOINT ["python", "inference_worker.py"]
