# Reranker on ONNX Runtime (fastembed). No PyTorch and no GPU libraries, so
# the image is a few hundred MB instead of several GB.
FROM python:3.11-slim AS build
ENV PIP_NO_CACHE_DIR=1 PIP_DISABLE_PIP_VERSION_CHECK=1
WORKDIR /app
COPY requirements.txt .
RUN python -m venv /venv && /venv/bin/pip install -r requirements.txt \
    && find /venv -name "__pycache__" -type d -prune -exec rm -rf {} + \
    && find /venv -name "tests" -type d -path "*site-packages*" -prune -exec rm -rf {} +

FROM python:3.11-slim
RUN apt-get update && apt-get install -y --no-install-recommends libgomp1 \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --create-home --uid 1000 app && mkdir -p /models && chown app /models
COPY --from=build /venv /venv
WORKDIR /app
COPY server.py .
ENV PATH=/venv/bin:$PATH \
    PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    RERANKER_MODEL=jinaai/jina-reranker-v2-base-multilingual \
    RERANKER_CACHE_DIR=/models
USER app
# The model downloads into /models on first start; mount a volume there so
# it is kept across restarts and rebuilds.
VOLUME ["/models"]
EXPOSE 8001
HEALTHCHECK --interval=30s --timeout=5s --start-period=180s --retries=3 \
    CMD python -c "import urllib.request; urllib.request.urlopen('http://127.0.0.1:8001/health', timeout=4)"
CMD ["uvicorn", "server:app", "--host", "0.0.0.0", "--port", "8001"]
