import os
import time
import socket
import struct
import cv2
import numpy as np
import requests
from ultralytics import YOLO

# 1. Initialize YOLOv8 Model (Automatically fetches nano weights optimized for edge devices)
MODEL_NAME = os.getenv("YOLO_MODEL", "yolov8n.pt")
SOCKET_PATH = os.getenv("IPC_SOCKET_PATH", "/tmp/sentinel_ipc/cctv_inference.sock")
GO_TRIGGER_URL = os.getenv("GO_TRIGGER_URL", "http://go_stream_core:7070/api/v1/perimeter-breach")
CONFIDENCE_THRESHOLD = float(os.getenv("CONFIDENCE_THRESHOLD", "0.75"))

print(f"🤖 Initializing YOLOv8 model ({MODEL_NAME})...")
model = YOLO(MODEL_NAME)
print("✅ YOLOv8 Model loaded successfully.")

def connect_and_process():
    print(f"Connecting to Go frame IPC pipe at {SOCKET_PATH}...")
    
    # Retry loop while Go server spins up and binds socket
    while True:
        try:
            client = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
            client.connect(SOCKET_PATH)
            print("🚀 Unix IPC Pipeline synchronization established. Listening for active frame data...")
            break
        except (socket.error, FileNotFoundError) as e:
            print(f"Waiting for Go socket ({e})... retrying in 2s")
            time.sleep(2)

    while True:
        try:
            # Read frame payload length prefix (4 bytes uint32 Big Endian)
            header = client.recv(4)
            if not header:
                print("EOF on IPC socket. Reconnecting...")
                break

            frame_len = struct.unpack(">I", header)[0]
            if frame_len <= 0 or frame_len > 50_000_000:
                continue

            # Read complete frame payload block
            data = bytearray()
            while len(data) < frame_len:
                packet = client.recv(min(4096, frame_len - len(data)))
                if not packet:
                    break
                data.extend(packet)

            if len(data) < frame_len:
                continue

            # Decode H.264 / JPEG buffer into OpenCV NumPy matrix
            nparr = np.frombuffer(data, np.uint8)
            frame = cv2.imdecode(nparr, cv2.IMREAD_COLOR)
            if frame is None:
                continue

            # Execute real-time YOLO classification
            results = model(frame, verbose=False)[0]
            for box in results.boxes:
                class_id = int(box.cls[0])
                label = model.names[class_id]
                confidence = float(box.conf[0])

                # Trigger tactical breach if target entity enters restricted vector
                if label in ["person", "car", "truck", "bus", "boat"] and confidence >= CONFIDENCE_THRESHOLD:
                    alert_payload = {
                        "asset_id": "DRONE-SURVEILLANCE-01",
                        "detected_entity": label.upper(),
                        "confidence_score": round(confidence * 100, 2),
                        "timestamp": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
                    }
                    print(f"🚨 [DETECTION ALERT] {alert_payload}")
                    try:
                        requests.post(GO_TRIGGER_URL, json=alert_payload, timeout=2)
                    except Exception as post_err:
                        print(f"Failed to post breach alert to Go API: {post_err}")

        except Exception as e:
            print(f"Inference stream processing error: {e}")
            time.sleep(1)
            break

if __name__ == "__main__":
    while True:
        try:
            connect_and_process()
        except KeyboardInterrupt:
            print("Shutting down worker.")
            break
        except Exception as ex:
            print(f"Worker crashed: {ex}. Restarting...")
            time.sleep(2)
