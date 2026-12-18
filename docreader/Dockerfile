# Two stages: build tools (grpc_tools, curl) stay in the first stage; the final
# image gets only the virtualenv, the generated gRPC code and the health probe.
FROM python:3.11-slim AS build
ENV PIP_NO_CACHE_DIR=1 PIP_DISABLE_PIP_VERSION_CHECK=1
RUN apt-get update && apt-get install -y --no-install-recommends curl ca-certificates \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY requirements.txt .
RUN python -m venv /venv && /venv/bin/pip install -r requirements.txt \
    # rapidocr pulls the desktop OpenCV (Qt/GL, ~300 MB); the headless build
    # has the same cv2 API without the GUI libraries.
    && CV=$(/venv/bin/pip show opencv-python 2>/dev/null | awk '/^Version:/{print $2}') \
    && if [ -n "$CV" ]; then /venv/bin/pip uninstall -y opencv-python \
         && /venv/bin/pip install "opencv-python-headless==$CV"; fi
COPY proto ./proto
RUN /venv/bin/python -m grpc_tools.protoc -I./proto --python_out=. --grpc_python_out=. proto/docreader.proto \
    && /venv/bin/pip uninstall -y grpcio-tools pip setuptools wheel \
    && find /venv -name "__pycache__" -type d -prune -exec rm -rf {} + \
    && find /venv -path "*site-packages*" -name "tests" -type d -prune -exec rm -rf {} +
RUN GRPC_HEALTH_PROBE_VERSION=v0.4.25 && \
    curl -fsSL --retry 5 --retry-delay 3 --retry-all-errors https://github.com/grpc-ecosystem/grpc-health-probe/releases/download/${GRPC_HEALTH_PROBE_VERSION}/grpc_health_probe-linux-amd64 -o /grpc_health_probe && \
    chmod +x /grpc_health_probe

FROM python:3.11-slim
# libgomp1: onnxruntime; libglib2.0-0: OpenCV. No libgl1 with headless OpenCV.
RUN apt-get update && apt-get install -y --no-install-recommends libgomp1 libglib2.0-0 \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --create-home --uid 1000 app
COPY --from=build /venv /venv
COPY --from=build /grpc_health_probe /usr/local/bin/grpc_health_probe
WORKDIR /app
COPY --from=build /app/docreader_pb2.py /app/docreader_pb2_grpc.py ./
COPY . .
ENV PATH=/venv/bin:$PATH PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1
USER app
EXPOSE 50051
HEALTHCHECK --interval=30s --timeout=10s --retries=3 \
    CMD grpc_health_probe -addr=:50051
CMD ["python", "server.py"]
